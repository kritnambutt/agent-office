// Package workfiles is a worker's folder as the phone sees it (/lite's Files): what's in a folder,
// one file to look at or take away, and a file put there from the phone. Every path is relative to
// the folder the worker works in, and none may lead out of it, through ".." or a link.
package workfiles

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// MaxUpload is the biggest file the phone may put in a folder.
const MaxUpload = 25 << 20

// MaxEntries is the most a folder's list says.
const MaxEntries = 1000

// skip are folders not worth showing on a phone, and that nobody should write into from one. The
// office's own data (.agent-office, when it keeps it in the project) holds sign-ins and tokens.
var skip = map[string]bool{".git": true, "node_modules": true, ".DS_Store": true, ".agent-office": true}

// Entry is one thing in a folder.
type Entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir,omitempty"`
	Size int64  `json:"size,omitempty"`
	// Mod is when it last changed, in ms since 1970.
	Mod int64 `json:"mod"`
}

// Folder is what a folder holds, folders first, then files by name.
type Folder struct {
	Path    string  `json:"path"` // relative to the worker's folder, "" for the folder itself
	Entries []Entry `json:"entries"`
	More    bool    `json:"more,omitempty"`
}

// Errors the routes answer with.
var (
	ErrOutside  = errors.New("that isn't in the worker's folder")
	ErrNotFound = errors.New("there's nothing there")
	ErrName     = errors.New("that isn't a name a file can have")
)

// Resolve is rel inside root on disk, links followed, and the cleaned rel: ErrOutside when it
// leads out of root, ErrNotFound when there's nothing there.
func Resolve(root, rel string) (full, clean string, err error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", ErrNotFound
	}
	clean = strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+rel)), "/")
	for _, part := range strings.Split(clean, "/") {
		if skip[part] {
			return "", "", ErrOutside
		}
	}
	full, err = filepath.EvalSymlinks(filepath.Join(realRoot, filepath.FromSlash(clean)))
	if err != nil {
		return "", "", ErrNotFound
	}
	if full != realRoot && !strings.HasPrefix(full, realRoot+string(filepath.Separator)) {
		return "", "", ErrOutside
	}
	return full, clean, nil
}

// List is what the folder rel in root holds.
func List(root, rel string) (Folder, error) {
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return Folder{}, err
	}
	items, err := os.ReadDir(full)
	if err != nil {
		return Folder{}, ErrNotFound
	}
	out := Folder{Path: clean, Entries: []Entry{}}
	for _, it := range items {
		if skip[it.Name()] {
			continue
		}
		if len(out.Entries) == MaxEntries {
			out.More = true
			break
		}
		info, err := it.Info()
		if err != nil {
			continue
		}
		e := Entry{Name: it.Name(), Mod: info.ModTime().UnixMilli()}
		if info.Mode()&fs.ModeSymlink != 0 {
			// A link counts as what it points at, if that's in the folder too.
			if st, err := os.Stat(filepath.Join(full, it.Name())); err == nil {
				info = st
			}
		}
		if info.IsDir() {
			e.Dir = true
		} else {
			e.Size = info.Size()
		}
		out.Entries = append(out.Entries, e)
	}
	sort.SliceStable(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out, nil
}

// pictures are the files the phone may show as what they are; anything else comes as text or to
// download, so nothing a worker wrote runs as a page of the office.
var pictures = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

// Type is the content type a file is served as: a picture's own, or plain text.
func Type(name string) string {
	if t, ok := pictures[strings.ToLower(filepath.Ext(name))]; ok {
		return t
	}
	return "text/plain; charset=utf-8"
}

var nameJunk = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]+`)

// SafeName is name as a file in a folder can have it: no folders, no control characters, not
// hidden, at most 120 bytes. "" when nothing is left.
func SafeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimFunc(nameJunk.ReplaceAllString(name, "-"), func(r rune) bool { return unicode.IsSpace(r) || r == '.' || r == '-' })
	if len(name) > 120 {
		ext := filepath.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		name = strings.TrimRight(name[:120-len(ext)], ".-") + ext
	}
	if name == "" || skip[name] {
		return ""
	}
	return name
}

// Save puts body in the folder dir of root as name, never over a file that's there: a taken name
// gets " 2", " 3"… before its ending. Where it went, relative to root.
func Save(root, dir, name string, body []byte) (string, error) {
	full, clean, err := Resolve(root, dir)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(full); err != nil || !st.IsDir() {
		return "", ErrNotFound
	}
	name = SafeName(name)
	if name == "" {
		return "", ErrName
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		try := name
		if i > 1 {
			try = stem + " " + itoa(i) + ext
		}
		f, err := os.OpenFile(filepath.Join(full, try), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(body)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(f.Name())
			return "", err
		}
		return strings.TrimPrefix(clean+"/"+try, "/"), nil
	}
	return "", ErrName
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
