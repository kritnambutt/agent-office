package code

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ignorer is the project's .gitignore files, as far as a walk has read them: the root's and each
// folder's own as the walk goes into it. Files git leaves out are files the code tools leave out.
type ignorer struct {
	rules []ignoreRule
}

type ignoreRule struct {
	base     string // the folder the .gitignore is in, relative to the root, with slashes ("" is the root)
	re       *regexp.Regexp
	neg      bool
	dirOnly  bool
	anchored bool
}

// load reads the .gitignore in rel (a folder relative to root, with slashes), if there is one.
func (ig *ignorer) load(root, rel string) {
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel), ".gitignore"))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		r := ignoreRule{base: rel}
		if strings.HasPrefix(line, "!") {
			r.neg, line = true, line[1:]
		} else if strings.HasPrefix(line, `\`) {
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			r.dirOnly, line = true, strings.TrimRight(line, "/")
		}
		if line == "" {
			continue
		}
		if strings.Contains(line, "/") {
			r.anchored, line = true, strings.TrimPrefix(line, "/")
		}
		re, err := regexp.Compile("^" + globRegexp(line) + "$")
		if err != nil {
			continue
		}
		r.re = re
		ig.rules = append(ig.rules, r)
	}
}

// ignored is whether git leaves rel (relative to the root, with slashes) out. The last rule
// that matches decides, as in git.
func (ig *ignorer) ignored(rel string, dir bool) bool {
	out := false
	for _, r := range ig.rules {
		if r.dirOnly && !dir {
			continue
		}
		sub := rel
		if r.base != "" {
			if !strings.HasPrefix(rel, r.base+"/") {
				continue
			}
			sub = rel[len(r.base)+1:]
		}
		if !r.anchored {
			sub = sub[strings.LastIndex(sub, "/")+1:]
		}
		if r.re.MatchString(sub) {
			out = !r.neg
		}
	}
	return out
}

// globRegexp is a .gitignore pattern as a regular expression: * and ? stay inside a folder, **
// crosses them.
func globRegexp(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case strings.HasPrefix(p[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(p[i:], "/**") && i+3 == len(p):
			b.WriteString("/.*")
			i += 2
		case strings.HasPrefix(p[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		case c == '[':
			if j := strings.IndexByte(p[i+1:], ']'); j >= 0 {
				class := p[i+1 : i+1+j]
				if strings.HasPrefix(class, "!") {
					class = "^" + class[1:]
				}
				b.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
				i += j + 1
			} else {
				b.WriteString(`\[`)
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	return b.String()
}

var skipDirs = map[string]bool{".git": true, "node_modules": true, "dist": true, "build": true, "vendor": true, ".venv": true, "venv": true, "__pycache__": true, ".agent-office": true}

// walkProject calls fn on root's files, as far as limit entries, leaving out the folders that are
// never source (skipDirs, and hidden ones when hidden is false) and whatever the project's
// .gitignore files leave out.
func walkProject(root string, limit int, hidden bool, fn func(p string, d fs.DirEntry) error) {
	ig := &ignorer{}
	n := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if n++; n > limit {
			return filepath.SkipAll
		}
		if err != nil {
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		rel := ""
		if p != root {
			r, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(r)
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || (!hidden && strings.HasPrefix(d.Name(), ".")) || ig.ignored(rel, true)) {
				return filepath.SkipDir
			}
			ig.load(root, rel)
			return nil
		}
		if ig.ignored(rel, false) {
			return nil
		}
		return fn(p, d)
	})
}
