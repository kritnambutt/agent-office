// Package docs is the bookshelf: every Markdown file in a floor's project, to read in the office
// (src/server/docs.ts). Git says which files are the project's (tracked, or new and not ignored),
// so node_modules, build output and the office's own .agent-office stay off the shelf. A folder
// that isn't a git checkout is walked instead, skipping the usual suspects.
package docs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/changes"
	"github.com/kritnambutt/agent-office/internal/collate"
)

const (
	maxDocs     = 5000
	maxDocBytes = 2 << 20
	maxPicture  = 10 << 20
	headBytes   = 4096
	fresh       = 3 * time.Second
	maxDepth    = 12
)

var skipDirs = map[string]bool{"node_modules": true, "dist": true, "build": true, "out": true, "target": true, "vendor": true, "coverage": true, "__pycache__": true, "venv": true}

// File is one Markdown file on the shelf.
type File struct {
	Path  string  `json:"path"`
	Title *string `json:"title,omitzero"`
	Size  int64   `json:"size"`
	Mtime int64   `json:"mtime"`
}

// List is the shelf: its files by path, and whether there were more than it holds.
type List struct {
	Files []File `json:"files"`
	More  bool   `json:"more"`
}

// Text is one doc's Markdown.
type Text struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// Failure is why a doc or picture can't be had, with its HTTP status.
type Failure struct {
	Status int
	Error  string
}

var (
	docExt  = regexp.MustCompile(`(?i)\.(md|markdown)$`)
	dotPart = regexp.MustCompile(`(^|/)\.\.?(/|$)`)
)

// IsDocPath is whether p is a Markdown file's path with no . or .. in it (src/shared/docs.ts).
func IsDocPath(p string) bool { return docExt.MatchString(p) && !dotPart.MatchString(p) }

// Docs is a floor's bookshelf.
type Docs struct {
	dir    string
	mu     sync.Mutex
	last   *List
	lastAt time.Time
	titles map[string]titled
	// listing serializes scans: a second asker waits for the first's.
	listing sync.Mutex
}

type titled struct {
	sig   string
	title *string
}

func New(dir string) *Docs { return &Docs{dir: dir, titles: map[string]titled{}} }

// List is every Markdown file in the project, by path.
func (d *Docs) List() List {
	d.listing.Lock()
	defer d.listing.Unlock()
	d.mu.Lock()
	if d.last != nil && time.Since(d.lastAt) < fresh {
		l := *d.last
		d.mu.Unlock()
		return l
	}
	d.mu.Unlock()
	l := d.scan()
	d.mu.Lock()
	d.last, d.lastAt = &l, time.Now()
	d.mu.Unlock()
	return l
}

func (d *Docs) scan() List {
	found, ok := gitDocs(d.dir)
	if !ok {
		found = walkDocs(d.dir)
	}
	var paths []string
	for _, p := range found {
		p = filepath.ToSlash(p)
		if IsDocPath(p) {
			paths = append(paths, p)
		}
	}
	slices.SortFunc(paths, collate.Compare)
	more := len(paths) > maxDocs
	if more {
		paths = paths[:maxDocs]
	}
	files := []File{}
	titles := map[string]titled{}
	for _, p := range paths {
		abs := filepath.Join(d.dir, p)
		st, err := os.Stat(abs)
		// Tracked but deleted, or a folder called something.md.
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		mtime := int64(math.Round(float64(st.ModTime().UnixNano()) / 1e6))
		sig := strconv.FormatInt(st.Size(), 10) + ":" + strconv.FormatInt(mtime, 10)
		known, ok := d.titles[p]
		if !ok || known.sig != sig {
			known = titled{sig: sig, title: Title(head(abs))}
		}
		titles[p] = known
		files = append(files, File{Path: p, Title: known.title, Size: st.Size(), Mtime: mtime})
	}
	d.mu.Lock()
	d.titles = titles
	d.mu.Unlock()
	return List{Files: files, More: more}
}

func itoa(n int64) string { return strings.TrimSpace(strings.Replace(fmtInt(n), "+", "", 1)) }

func fmtInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			break
		}
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// gitDocs is the paths git lists, or false when the folder isn't in a git checkout (or there's no git).
func gitDocs(dir string) ([]string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ":(icase)*.md", ":(icase)*.markdown")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	seen := map[string]bool{}
	var list []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" && !seen[p] {
			seen[p] = true
			list = append(list, p)
		}
	}
	return list, true
}

// walkDocs is, without git, the Markdown under dir, not following links or going into hidden or
// build folders.
func walkDocs(dir string) []string {
	type item struct {
		rel   string
		depth int
	}
	var out []string
	queue := []item{{"", 0}}
	for len(queue) > 0 && len(out) <= maxDocs {
		it := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(filepath.Join(dir, it.rel))
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := e.Name()
			if it.rel != "" {
				p = it.rel + "/" + e.Name()
			}
			switch {
			case e.IsDir():
				if it.depth < maxDepth && !strings.HasPrefix(e.Name(), ".") && !skipDirs[e.Name()] {
					queue = append(queue, item{p, it.depth + 1})
				}
			case e.Type().IsRegular() && IsDocPath(p):
				out = append(out, p)
			}
		}
	}
	return out
}

func head(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, headBytes)
	n, _ := io.ReadFull(f, b)
	return strings.ToValidUTF8(string(b[:n]), "\uFFFD")
}

// Read is one doc's Markdown. Only Markdown, and only inside the project (not through a link out of it).
func (d *Docs) Read(file string) (Text, *Failure) {
	if !IsDocPath(file) {
		return Text{}, &Failure{415, "Only Markdown files are on the bookshelf"}
	}
	b, f := d.inside(file, maxDocBytes, "That file is over 2 MB")
	if f != nil {
		return Text{}, f
	}
	return Text{Path: file, Text: strings.ToValidUTF8(string(b), "\uFFFD")}, nil
}

// Picture is a picture a doc shows, from the project, and its type.
func (d *Docs) Picture(file string) (string, []byte, *Failure) {
	typ := changes.ImageType(file)
	if typ == "" {
		return "", nil, &Failure{415, "Only pictures"}
	}
	b, f := d.inside(file, maxPicture, "That picture is over 10 MB")
	return typ, b, f
}

func (d *Docs) inside(file string, limit int64, tooBig string) ([]byte, *Failure) {
	abs := changes.InsideCheckout(d.dir, file)
	if abs == "" {
		return nil, &Failure{404, "That file is not in the project"}
	}
	st, err := os.Stat(abs)
	if err == nil && !st.Mode().IsRegular() {
		return nil, &Failure{404, "That is not a file"}
	}
	if err == nil && st.Size() > limit {
		return nil, &Failure{413, tooBig}
	}
	var b []byte
	if err == nil {
		b, err = os.ReadFile(abs)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &Failure{404, "That file is gone"}
	}
	if err != nil {
		return nil, &Failure{500, err.Error()}
	}
	return b, nil
}

var (
	frontMatter = regexp.MustCompile(`^---\r?\n([\s\S]*?)\r?\n---\r?\n`)
	frontTitle  = regexp.MustCompile(`(?m)^title:\s*["']?(.+?)["']?\s*$`)
	fence       = regexp.MustCompile(`^\s*(` + "```" + `|~~~)`)
	atx         = regexp.MustCompile(`^ {0,3}#{1,6}\s+(.+?)\s*#*\s*$`)
	htmlHeading = regexp.MustCompile(`(?i)<h[12][^>]*>([\s\S]*?)</h[12]>`)
	underline   = regexp.MustCompile(`^ {0,3}(=+|-+)\s*$`)
	listish     = regexp.MustCompile(`^\s*[-*+>|]`)
	lineBreak   = regexp.MustCompile(`\r?\n`)
	tags        = regexp.MustCompile(`<[^>]*>`)
	images      = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	links       = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	marks       = regexp.MustCompile("[*_`]")
	spaces      = regexp.MustCompile(`\s+`)
)

// Title is what a doc calls itself, from its first few KB: a `title:` in its front matter, else
// its first heading (# Title, Title over ===, or an HTML <h1> as some READMEs have).
func Title(head string) *string {
	text := strings.TrimPrefix(head, "\uFEFF")
	if m := frontMatter.FindStringSubmatch(text); m != nil {
		if t := frontTitle.FindStringSubmatch(m[1]); t != nil {
			return clean(t[1])
		}
		text = text[len(m[0]):]
	}
	fenced := false
	lines := lineBreak.Split(text, -1)
	for i, line := range lines {
		if fence.MatchString(line) {
			fenced = !fenced
		}
		if fenced {
			continue
		}
		if m := atx.FindStringSubmatch(line); m != nil {
			return clean(m[1])
		}
		if m := htmlHeading.FindStringSubmatch(line); m != nil && clean(m[1]) != nil {
			return clean(m[1])
		}
		next := ""
		if i+1 < len(lines) {
			next = lines[i+1]
		}
		if strings.TrimSpace(line) != "" && underline.MatchString(next) && !listish.MatchString(line) {
			return clean(line)
		}
	}
	return nil
}

// clean is a heading's words without markup: tags, images, link targets, emphasis and code ticks.
func clean(s string) *string {
	t := tags.ReplaceAllString(s, "")
	t = images.ReplaceAllString(t, "")
	t = links.ReplaceAllString(t, "$1")
	t = marks.ReplaceAllString(t, "")
	t = strings.TrimSpace(spaces.ReplaceAllString(t, " "))
	if t == "" {
		return nil
	}
	t = cut(t, 120)
	return &t
}

// cut is s's first n UTF-16 units, as JavaScript's slice.
func cut(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r > 0xffff {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}
