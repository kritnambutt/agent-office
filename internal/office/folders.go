package office

// The elevator's folder picker: the folders in one folder on the office's machine, so an admin can
// pick the projects already checked out there and make them floors, without typing their paths
// (src/server/folders.ts).

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// maxFolders is the most folders one listing holds.
const maxFolders = 500

// skipFolders are folders nobody keeps a project in, that are slow or big to look through.
var skipFolders = map[string]bool{"node_modules": true, "Library": true, "Applications": true, "System": true, "proc": true, "sys": true, "dev": true}

var originURL = regexp.MustCompile(`\[remote "origin"\][^\[]*?\burl\s*=\s*(\S+)`)

// homeRelative is p under home as ~/…, the way people read it and floor.add takes it.
func homeRelative(p, home string) string {
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// originOf is the GitHub repository a checkout's origin points at, from its .git/config (no git to
// run for every folder).
func originOf(gitDir string) string {
	raw, err := os.ReadFile(filepath.Join(gitDir, "config"))
	if err != nil {
		return ""
	}
	m := originURL.FindStringSubmatch(string(raw))
	if m == nil || !onGitHub.MatchString(m[1]) {
		return ""
	}
	return normalizeRepo(m[1])
}

func realDir(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	abs, _ := filepath.Abs(p)
	return abs
}

// listFolders is the folders in dir (the home folder when none), hidden ones left out, each marked
// when it's a git checkout and when it's already one of floors.
func listFolders(dir string, floors []FloorDef, home string) (protocol.FloorFoldersMsg, error) {
	t := jsTrim(dir)
	if t == "" {
		t = "~"
	}
	if t == "~" || tildeSlash.MatchString(t) {
		t = filepath.Join(home, t[1:])
	}
	abs, _ := filepath.Abs(t)
	st, err := os.Stat(abs)
	if err != nil {
		return protocol.FloorFoldersMsg{}, fmt.Errorf("There's no folder at %s", homeRelative(abs, home))
	}
	if !st.IsDir() {
		return protocol.FloorFoldersMsg{}, fmt.Errorf("%s isn't a folder", homeRelative(abs, home))
	}
	floorAt := map[string]string{}
	for _, f := range floors {
		floorAt[realDir(f.Dir)] = f.ID
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return protocol.FloorFoldersMsg{}, err
	}
	var names []os.DirEntry
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") && !skipFolders[e.Name()] && (e.IsDir() || e.Type()&os.ModeSymlink != 0) {
			names = append(names, e)
		}
	}
	sort.SliceStable(names, func(i, j int) bool { return naturalLess(names[i].Name(), names[j].Name()) })
	if len(names) > maxFolders {
		names = names[:maxFolders]
	}
	folders := []protocol.FolderEntry{}
	for _, e := range names {
		at := filepath.Join(abs, e.Name())
		// A link to a file isn't a folder.
		if e.Type()&os.ModeSymlink != 0 {
			if s, err := os.Stat(at); err != nil || !s.IsDir() {
				continue
			}
		}
		entry := protocol.FolderEntry{Name: e.Name(), Path: homeRelative(at, home)}
		if g, err := os.Stat(filepath.Join(at, ".git")); err == nil {
			yes := true
			entry.Checkout = &yes
			// A worktree's .git is a file pointing elsewhere; its origin is the main checkout's.
			if g.IsDir() {
				if repo := originOf(filepath.Join(at, ".git")); repo != "" {
					entry.Repo = &repo
				}
			}
		}
		if id, ok := floorAt[realDir(at)]; ok {
			entry.Floor = &id
		}
		folders = append(folders, entry)
	}
	out := protocol.FloorFoldersMsg{T: "floor.folders", Dir: homeRelative(abs, home), Folders: folders}
	if up := filepath.Dir(abs); up != abs {
		parent := homeRelative(up, home)
		out.Parent = &parent
	}
	return out, nil
}

// naturalLess orders names as localeCompare with base sensitivity and numeric runs does, near enough:
// case left aside, and runs of digits by their value.
func naturalLess(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if unicode.IsDigit(ra[i]) && unicode.IsDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			na, nb := strings.TrimLeft(string(ra[si:i]), "0"), strings.TrimLeft(string(rb[sj:j]), "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		ca, cb := unicode.ToLower(ra[i]), unicode.ToLower(rb[j])
		if ca != cb {
			return ca < cb
		}
		i++
		j++
	}
	return len(ra)-i < len(rb)-j
}
