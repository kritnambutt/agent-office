package code

// The tools beyond outline, symbol, refs, diagnostics, rename and edit_symbol: impls, read_range,
// grep and insert_symbol.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Implementations is where the symbol at p in file is implemented: an interface's types, an
// abstract method's overrides.
func (s *Server) Implementations(ctx context.Context, file string, p Position) ([]Location, error) {
	s.refresh()
	if _, _, err := s.sync(file); err != nil {
		return nil, err
	}
	s.settle(ctx)
	var raw json.RawMessage
	if err := s.conn.call(ctx, "textDocument/implementation", s.at(file, p), &raw); err != nil {
		return nil, err
	}
	return locations(raw), nil
}

// locations reads what a server gives for "where": a Location, a list of them, or LocationLinks.
func locations(raw json.RawMessage) []Location {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if raw[0] == '{' {
		var one Location
		if json.Unmarshal(raw, &one) == nil && one.URI != "" {
			return []Location{one}
		}
		return nil
	}
	var mixed []struct {
		URI         string `json:"uri"`
		Range       Range  `json:"range"`
		TargetURI   string `json:"targetUri"`
		TargetRange Range  `json:"targetSelectionRange"`
	}
	if json.Unmarshal(raw, &mixed) != nil {
		return nil
	}
	out := make([]Location, 0, len(mixed))
	for _, m := range mixed {
		if m.URI != "" {
			out = append(out, Location{URI: m.URI, Range: m.Range})
		} else if m.TargetURI != "" {
			out = append(out, Location{URI: m.TargetURI, Range: m.TargetRange})
		}
	}
	return out
}

// sourceLine is line n (from 0) of a file's lines, trimmed and cut to 160 characters.
func sourceLine(ls []string, n int) string {
	if n >= len(ls) {
		return ""
	}
	src := strings.TrimSpace(ls[n])
	if utf8.RuneCountInString(src) > 160 {
		src = string([]rune(src)[:157]) + "..."
	}
	return src
}

func (t Tools) impls(ctx context.Context, r Request) (string, error) {
	x, err := t.one(ctx, r)
	if err != nil {
		return "", err
	}
	s, err := t.server(ctx, x.file)
	if err != nil {
		return "", err
	}
	locs, err := s.Implementations(ctx, x.file, x.sym.SelectionRange.Start)
	if err != nil {
		return "", err
	}
	locs = slices.DeleteFunc(locs, func(l Location) bool {
		return uriPath(l.URI) == x.file && l.Range.Start.Line == x.sym.SelectionRange.Start.Line
	})
	slices.SortFunc(locs, func(a, b Location) int {
		if c := strings.Compare(a.URI, b.URI); c != 0 {
			return c
		}
		return a.Range.Start.Line - b.Range.Start.Line
	})
	var b strings.Builder
	fmt.Fprintf(&b, "%s of %s (%s)", count(len(locs), "implementation"), strings.Join(x.path, "/"), t.line(x))
	texts := map[string][]string{}
	for _, l := range locs {
		f := uriPath(l.URI)
		if _, ok := texts[f]; !ok {
			data, _ := os.ReadFile(f)
			texts[f] = strings.Split(string(data), "\n")
		}
		fmt.Fprintf(&b, "\n%s:%d: %s", t.rel(f), l.Range.Start.Line+1, sourceLine(texts[f], l.Range.Start.Line))
	}
	return b.String(), nil
}

// readRangeMost is how many lines read_range gives when it isn't told where to stop.
const readRangeMost = 200

func (t Tools) readRange(r Request) (string, error) {
	p, err := t.path(r.File)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	all := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	start, end := max(r.Start, 1), r.End
	if end <= 0 {
		end = start + readRangeMost - 1
	}
	if end < start {
		return "", usage("end (%d) is before start (%d)", end, start)
	}
	if start > len(all) {
		return "", usage("%s has %d lines", t.rel(p), len(all))
	}
	end = min(end, len(all))
	var b strings.Builder
	fmt.Fprintf(&b, "%s L%d-%d of %d", t.rel(p), start, end, len(all))
	width := len(fmt.Sprint(end))
	for i := start; i <= end; i++ {
		fmt.Fprintf(&b, "\n%*d  %s", width, i, all[i-1])
	}
	return b.String(), nil
}

// grepMost is how many matching lines grep gives, and grepFileMost the biggest file it reads.
const (
	grepMost     = 200
	grepFileMost = 2 << 20
)

func (t Tools) grep(r Request) (string, error) {
	if r.Pattern == "" {
		return "", usage("give a pattern (a Go regular expression)")
	}
	re, err := regexp.Compile(r.Pattern)
	if err != nil {
		return "", usage("pattern: %v", err)
	}
	where := t.Root
	if r.File != "" {
		if where, err = t.path(r.File); err != nil {
			return "", err
		}
	}
	var glob *regexp.Regexp
	if r.Glob != "" {
		// As .gitignore reads one: without a slash it's a file's name, with one a path from the root.
		if glob, err = regexp.Compile("^" + globRegexp(strings.TrimPrefix(r.Glob, "/")) + "$"); err != nil {
			return "", usage("glob: %v", err)
		}
	}
	var b strings.Builder
	n, files := 0, 0
	more := false
	look := func(p string) error {
		if glob != nil {
			name := t.rel(p)
			if !strings.Contains(r.Glob, "/") {
				name = filepath.Base(p)
			}
			if !glob.MatchString(name) {
				return nil
			}
		}
		info, err := os.Stat(p)
		if err != nil || info.Size() > grepFileMost {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			return nil
		}
		hit := false
		for i, line := range strings.Split(string(data), "\n") {
			if !re.MatchString(line) {
				continue
			}
			if n == grepMost {
				more = true
				return filepath.SkipAll
			}
			if !hit {
				hit = true
				files++
			}
			n++
			fmt.Fprintf(&b, "\n%s:%d: %s", t.rel(p), i+1, sourceLine([]string{line}, 0))
		}
		return nil
	}
	if info, err := os.Stat(where); err == nil && !info.IsDir() {
		_ = look(where)
	} else {
		walkProject(where, 50000, false, func(p string, _ fs.DirEntry) error { return look(p) })
	}
	matches := "1 match"
	if n != 1 {
		matches = fmt.Sprintf("%d matches", n)
	}
	head := fmt.Sprintf("%s in %s", matches, count(files, "file"))
	if n == 0 {
		head = "No matches"
	}
	if more {
		head = fmt.Sprintf("The first %d matches (there are more: narrow it with file or glob)", grepMost)
	}
	return head + b.String(), nil
}

func (t Tools) insert(ctx context.Context, r Request) (string, error) {
	if r.Text == "" {
		return "", usage("give the text to insert")
	}
	if r.Where != "" && r.Where != "before" && r.Where != "after" {
		return "", usage("where is before or after (after if not set)")
	}
	x, err := t.one(ctx, r)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(x.file)
	if err != nil {
		return "", err
	}
	all := strings.SplitAfter(string(data), "\n")
	at := x.sym.Range.End.Line + 1
	if r.Where == "before" {
		at = x.sym.Range.Start.Line
	}
	if at > len(all) {
		return "", fmt.Errorf("the symbol's lines aren't in the file any more")
	}
	text := r.Text
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if at == len(all) && len(all) > 0 && !strings.HasSuffix(all[len(all)-1], "\n") {
		text = "\n" + text
	}
	out := strings.Join(all[:at], "") + text + strings.Join(all[at:], "")
	if err := writeKeepingMode(x.file, out); err != nil {
		return "", err
	}
	if s, err := t.server(ctx, x.file); err == nil {
		s.changed([]string{x.file})
	}
	where := "after"
	if r.Where == "before" {
		where = "before"
	}
	return fmt.Sprintf("Inserted %s %s %s in %s, at line %d.", count(strings.Count(text, "\n"), "line"), where, strings.Join(x.path, "/"), t.rel(x.file), at+1), nil
}
