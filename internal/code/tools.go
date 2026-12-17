package code

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxAnswer is the longest answer a tool gives, unless it's asked for a longer one: past it, it
// says to narrow the question rather than pour out everything.
const MaxAnswer = 20000

// Request is one call of the office's code tools.
type Request struct {
	Tool string `json:"tool"`
	// File is relative to the project's root (an absolute path inside it works too).
	File string `json:"file,omitempty"`
	// Symbol is a name path: a name, or names from the outside in (Server/Start, Class/method).
	// A leading / means from the top of the file.
	Symbol   string `json:"symbol,omitempty"`
	Depth    *int   `json:"depth,omitempty"`
	Body     bool   `json:"body,omitempty"`
	NewName  string `json:"new_name,omitempty"`
	Text     string `json:"text,omitempty"`
	MaxChars int    `json:"max_chars,omitempty"`
	// Start and End are lines, from 1, for read_range.
	Start int `json:"start,omitempty"`
	End   int `json:"end,omitempty"`
	// Pattern is grep's regular expression, Glob the files it looks in (*.go, src/**/*.ts).
	Pattern string `json:"pattern,omitempty"`
	Glob    string `json:"glob,omitempty"`
	// Where is insert_symbol's place: before or after (the default) the symbol.
	Where string `json:"where,omitempty"`
}

// Tools runs Requests on one project root with the pool's servers.
type Tools struct {
	Pool *Pool
	Root string
	// Cache keeps files' symbols between calls and restarts; nil keeps none.
	Cache *Cache
}

// ErrUsage is a request the tool can't take as it is: what's wrong goes back to the agent.
var ErrUsage = errors.New("usage")

func usage(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, a...))
}

// Run is a tool's answer.
func (t Tools) Run(ctx context.Context, r Request) (string, error) {
	var out string
	var err error
	switch r.Tool {
	case "outline":
		out, err = t.outline(ctx, r)
	case "symbol":
		out, err = t.symbol(ctx, r)
	case "refs":
		out, err = t.refs(ctx, r)
	case "diagnostics":
		out, err = t.diagnostics(ctx, r)
	case "rename":
		out, err = t.rename(ctx, r)
	case "edit_symbol", "replace_symbol":
		out, err = t.replace(ctx, r)
	case "impls":
		out, err = t.impls(ctx, r)
	case "read_range":
		out, err = t.readRange(r)
	case "grep":
		out, err = t.grep(r)
	case "insert_symbol":
		out, err = t.insert(ctx, r)
	default:
		return "", usage("no tool %q", r.Tool)
	}
	if err != nil {
		return "", err
	}
	max := r.MaxChars
	if max <= 0 {
		max = MaxAnswer
	}
	if utf8.RuneCountInString(out) > max {
		return fmt.Sprintf("The answer is %d characters, over the limit of %d. Narrow it (a file, a longer name path, a smaller depth, body off) or raise max_chars.", utf8.RuneCountInString(out), max), nil
	}
	return out, nil
}

// path is r.File as a path inside the root.
func (t Tools) path(file string) (string, error) {
	if file == "" {
		return "", usage("give a file")
	}
	p := file
	if !filepath.IsAbs(p) {
		p = filepath.Join(t.Root, p)
	}
	p = filepath.Clean(p)
	rel, err := filepath.Rel(t.Root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", usage("%s isn't in the project", file)
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		if root, err := filepath.EvalSymlinks(t.Root); err == nil {
			if rel, err := filepath.Rel(root, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", usage("%s isn't in the project", file)
			}
		}
	}
	return p, nil
}

func (t Tools) rel(p string) string {
	if r, err := filepath.Rel(t.Root, p); err == nil && !strings.HasPrefix(r, "..") {
		return filepath.ToSlash(r)
	}
	return p
}

func (t Tools) server(ctx context.Context, file string) (*Server, error) {
	l, ok := LangOf(file)
	if !ok {
		return nil, usage("no language server for %s files", filepath.Ext(file))
	}
	return t.Pool.Server(ctx, l, t.Root)
}

// found is a symbol and the file and name path it has.
type found struct {
	file string
	path []string
	sym  DocumentSymbol
}

var receiver = regexp.MustCompile(`^\(\*?([A-Za-z_][A-Za-z0-9_]*)(?:\[[^\]]*\])?\)\.(.+)$`)

// segments is a symbol's name as name path segments: Go's methods, "(*T).M", are T/M.
func segments(name string) []string {
	if m := receiver.FindStringSubmatch(name); m != nil {
		return []string{m[1], m[2]}
	}
	return []string{name}
}

func flatten(file string, syms []DocumentSymbol, parent []string, out *[]found) {
	for _, s := range syms {
		p := append(slices.Clone(parent), segments(s.Name)...)
		if s.Location != nil {
			// A flat answer: the container is its parent.
			s.Range, s.SelectionRange = s.Location.Range, s.Location.Range
			if s.ContainerName != "" && len(p) == 1 {
				p = []string{s.ContainerName, p[0]}
			}
		}
		*out = append(*out, found{file: file, path: p, sym: s})
		flatten(file, s.Children, p, out)
	}
}

// matches: path is what query names.
func matches(path []string, query string) bool {
	abs := strings.HasPrefix(query, "/")
	q := strings.Split(strings.Trim(query, "/"), "/")
	if len(q) > len(path) || (abs && len(q) != len(path)) {
		return false
	}
	return slices.Equal(path[len(path)-len(q):], q)
}

// find is the symbols r.Symbol names: in r.File, or anywhere in the project.
func (t Tools) find(ctx context.Context, r Request) ([]found, error) {
	if r.Symbol == "" {
		return nil, usage("give a symbol (a name path like Server/Start)")
	}
	var files []string
	if r.File != "" {
		p, err := t.path(r.File)
		if err != nil {
			return nil, err
		}
		files = []string{p}
	} else {
		last := strings.Split(strings.Trim(r.Symbol, "/"), "/")
		name := last[len(last)-1]
		langs := ProjectLangs(t.Root)
		if len(langs) == 0 {
			return nil, usage("say which file: the project has no go.mod, package.json or pyproject.toml to go by")
		}
		seen := map[string]bool{}
		var errs []string
		for _, l := range langs {
			s, err := t.Pool.Server(ctx, l, t.Root)
			if err != nil {
				errs = append(errs, err.Error())
				continue
			}
			syms, err := t.workspaceSymbols(ctx, s, name)
			if err != nil {
				errs = append(errs, err.Error())
				continue
			}
			for _, sym := range syms {
				if sym.Location == nil {
					continue
				}
				segs := segments(sym.Name)
				if i := strings.LastIndex(sym.Name, "."); len(segs) == 1 && i > 0 && l.ID == "go" {
					segs = []string{sym.Name[:i], sym.Name[i+1:]}
				}
				f := uriPath(sym.Location.URI)
				if segs[len(segs)-1] == name && !seen[f] && t.inRoot(f) {
					seen[f] = true
					files = append(files, f)
				}
			}
		}
		if len(files) == 0 {
			if len(errs) > 0 {
				return nil, errors.New(strings.Join(errs, "; "))
			}
			return nil, nil
		}
		if len(files) > 30 {
			files = files[:30]
		}
	}
	var out []found
	for _, f := range files {
		syms, err := t.symbols(ctx, f)
		if err != nil {
			return nil, err
		}
		var all []found
		flatten(f, syms, nil, &all)
		for _, x := range all {
			if matches(x.path, r.Symbol) {
				out = append(out, x)
			}
		}
	}
	return out, nil
}

func (t Tools) inRoot(f string) bool {
	rel, err := filepath.Rel(t.Root, f)
	return err == nil && !strings.HasPrefix(rel, "..")
}

// workspaceSymbols is s's project-wide search for name. TypeScript's server knows a project only
// once one of its files is open, so it opens one first.
func (t Tools) workspaceSymbols(ctx context.Context, s *Server, name string) ([]DocumentSymbol, error) {
	syms, err := s.WorkspaceSymbols(ctx, name)
	if s.Lang.ID != "typescript" || (err == nil && len(syms) > 0) {
		return syms, err
	}
	if f := firstFile(t.Root, s.Lang); f != "" {
		if _, _, err := s.sync(f); err == nil {
			return s.WorkspaceSymbols(ctx, name)
		}
	}
	return syms, err
}

// firstFile is a file of l's under root, looking at no more than a few thousand entries.
func firstFile(root string, l Lang) string {
	found := ""
	walkProject(root, 5000, true, func(p string, d fs.DirEntry) error {
		if _, ok := l.Exts[strings.ToLower(filepath.Ext(p))]; ok && !strings.HasSuffix(p, ".d.ts") {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// one is the single symbol r names, or a usage error that lists them when there are several.
func (t Tools) one(ctx context.Context, r Request) (found, error) {
	all, err := t.find(ctx, r)
	if err != nil {
		return found{}, err
	}
	switch len(all) {
	case 0:
		return found{}, usage("no symbol %s%s", r.Symbol, t.in(r.File))
	case 1:
		return all[0], nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d symbols match %s; give a file or a longer name path:", len(all), r.Symbol)
	for _, x := range all[:min(len(all), 20)] {
		fmt.Fprintf(&b, "\n%s", t.line(x))
	}
	return found{}, usage("%s", b.String())
}

func (t Tools) in(file string) string {
	if file == "" {
		return ""
	}
	return " in " + file
}

// line is a symbol in a few words: file:L12-30 method Server/Start.
func (t Tools) line(x found) string {
	s := fmt.Sprintf("%s:L%d-%d %s %s", t.rel(x.file), x.sym.Range.Start.Line+1, x.sym.Range.End.Line+1, kindName(x.sym.Kind), strings.Join(x.path, "/"))
	if x.sym.Detail != "" && len(x.sym.Detail) < 120 {
		s += "  " + strings.ReplaceAll(x.sym.Detail, "\n", " ")
	}
	return s
}

func (t Tools) outline(ctx context.Context, r Request) (string, error) {
	p, err := t.path(r.File)
	if err != nil {
		return "", err
	}
	syms, err := t.symbols(ctx, p)
	if err != nil {
		return "", err
	}
	depth := 1
	if r.Depth != nil {
		depth = *r.Depth
	}
	var b strings.Builder
	b.WriteString(t.rel(p))
	var walk func([]DocumentSymbol, int)
	walk = func(syms []DocumentSymbol, level int) {
		for _, s := range syms {
			if level > 0 && r.Depth == nil && minor(s.Kind) {
				continue
			}
			rg := s.Range
			if s.Location != nil {
				rg = s.Location.Range
			}
			fmt.Fprintf(&b, "\n%s%s %s L%d-%d", strings.Repeat("  ", level), kindName(s.Kind), s.Name, rg.Start.Line+1, rg.End.Line+1)
			if level < depth {
				walk(s.Children, level+1)
			}
		}
	}
	walk(syms, 0)
	if len(syms) == 0 {
		b.WriteString("\n(no symbols)")
	}
	return b.String(), nil
}

// minor kinds (fields, properties, variables) are left out below the top unless a depth is asked.
func minor(kind int) bool {
	switch kind {
	case 7, 8, 13, 14, 15, 16, 17, 18, 20, 21, 22, 26:
		return true
	}
	return false
}

func (t Tools) symbol(ctx context.Context, r Request) (string, error) {
	all, err := t.find(ctx, r)
	if err != nil {
		return "", err
	}
	if len(all) == 0 {
		return fmt.Sprintf("No symbol %s%s.", r.Symbol, t.in(r.File)), nil
	}
	var b strings.Builder
	for i, x := range all {
		if i == 20 {
			fmt.Fprintf(&b, "\n… and %d more: give a file or a longer name path", len(all)-20)
			break
		}
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(t.line(x))
		if r.Body {
			text, err := os.ReadFile(x.file)
			if err != nil {
				return "", err
			}
			b.WriteString("\n")
			b.WriteString(lines(string(text), x.sym.Range.Start.Line, x.sym.Range.End.Line))
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func (t Tools) refs(ctx context.Context, r Request) (string, error) {
	x, err := t.one(ctx, r)
	if err != nil {
		return "", err
	}
	s, err := t.server(ctx, x.file)
	if err != nil {
		return "", err
	}
	locs, err := s.References(ctx, x.file, x.sym.SelectionRange.Start)
	if err != nil {
		return "", err
	}
	slices.SortFunc(locs, func(a, b Location) int {
		if c := strings.Compare(a.URI, b.URI); c != 0 {
			return c
		}
		return a.Range.Start.Line - b.Range.Start.Line
	})
	var b strings.Builder
	plural := "s"
	if len(locs) == 1 {
		plural = ""
	}
	fmt.Fprintf(&b, "%d reference%s to %s (%s)", len(locs), plural, strings.Join(x.path, "/"), t.line(x))
	texts := map[string][]string{}
	for _, l := range locs {
		f := uriPath(l.URI)
		if _, ok := texts[f]; !ok {
			data, _ := os.ReadFile(f)
			texts[f] = strings.Split(string(data), "\n")
		}
		src := ""
		if ls := texts[f]; l.Range.Start.Line < len(ls) {
			src = strings.TrimSpace(ls[l.Range.Start.Line])
			if utf8.RuneCountInString(src) > 160 {
				src = string([]rune(src)[:157]) + "..."
			}
		}
		fmt.Fprintf(&b, "\n%s:%d: %s", t.rel(f), l.Range.Start.Line+1, src)
	}
	return b.String(), nil
}

var severities = []string{"", "error", "warning", "info", "hint"}

func (t Tools) diagnostics(ctx context.Context, r Request) (string, error) {
	p, err := t.path(r.File)
	if err != nil {
		return "", err
	}
	s, err := t.server(ctx, p)
	if err != nil {
		return "", err
	}
	diags, err := s.Diagnostics(ctx, p, 5*time.Second)
	if err != nil {
		return "", err
	}
	if len(diags) == 0 {
		return t.rel(p) + ": no problems found", nil
	}
	slices.SortFunc(diags, func(a, b Diagnostic) int { return a.Range.Start.Line - b.Range.Start.Line })
	var b strings.Builder
	for i, d := range diags {
		if i > 0 {
			b.WriteString("\n")
		}
		sev := "problem"
		if d.Severity > 0 && d.Severity < len(severities) {
			sev = severities[d.Severity]
		}
		fmt.Fprintf(&b, "%s:%d:%d %s: %s", t.rel(p), d.Range.Start.Line+1, d.Range.Start.Character+1, sev, strings.ReplaceAll(d.Message, "\n", " "))
		if d.Source != "" {
			fmt.Fprintf(&b, " (%s)", d.Source)
		}
	}
	return b.String(), nil
}

func (t Tools) rename(ctx context.Context, r Request) (string, error) {
	if r.NewName == "" {
		return "", usage("give new_name")
	}
	x, err := t.one(ctx, r)
	if err != nil {
		return "", err
	}
	s, err := t.server(ctx, x.file)
	if err != nil {
		return "", err
	}
	edit, err := s.Rename(ctx, x.file, x.sym.SelectionRange.Start, r.NewName)
	if err != nil {
		return "", err
	}
	byFile := map[string][]TextEdit{}
	for uri, edits := range edit.Changes {
		byFile[uriPath(uri)] = append(byFile[uriPath(uri)], edits...)
	}
	for _, dc := range edit.DocumentChanges {
		if dc.Kind != "" {
			return "", fmt.Errorf("the rename would %s a file, which the tool doesn't do", dc.Kind)
		}
		byFile[uriPath(dc.TextDocument.URI)] = append(byFile[uriPath(dc.TextDocument.URI)], dc.Edits...)
	}
	if len(byFile) == 0 {
		return "Nothing to rename.", nil
	}
	files := make([]string, 0, len(byFile))
	n := 0
	for f, edits := range byFile {
		if !t.inRoot(f) {
			return "", fmt.Errorf("the rename would change %s, outside the project", f)
		}
		files = append(files, f)
		n += len(edits)
	}
	slices.Sort(files)
	for _, f := range files {
		if err := applyEdits(f, byFile[f]); err != nil {
			return "", fmt.Errorf("%s: %v", t.rel(f), err)
		}
	}
	s.changed(files)
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = t.rel(f)
	}
	return fmt.Sprintf("Renamed %s to %s: %d edits in %s (%s).", strings.Join(x.path, "/"), r.NewName, n, count(len(files), "file"), strings.Join(names, ", ")), nil
}

func (t Tools) replace(ctx context.Context, r Request) (string, error) {
	x, err := t.one(ctx, r)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(x.file)
	if err != nil {
		return "", err
	}
	all := strings.SplitAfter(string(data), "\n")
	start, end := x.sym.Range.Start.Line, x.sym.Range.End.Line
	if end >= len(all) {
		return "", fmt.Errorf("the symbol's lines aren't in the file any more")
	}
	text := r.Text
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	out := strings.Join(all[:start], "") + text + strings.Join(all[end+1:], "")
	if err := writeKeepingMode(x.file, out); err != nil {
		return "", err
	}
	s, err := t.server(ctx, x.file)
	if err == nil {
		s.changed([]string{x.file})
	}
	return fmt.Sprintf("Replaced %s in %s (lines %d-%d, now %d lines).", strings.Join(x.path, "/"), t.rel(x.file), start+1, end+1, strings.Count(text, "\n")), nil
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// lines is text's lines from..to (from 0), whole.
func lines(text string, from, to int) string {
	all := strings.Split(text, "\n")
	if from >= len(all) {
		return ""
	}
	return strings.Join(all[from:min(to+1, len(all))], "\n")
}

// applyEdits makes LSP edits to a file.
func applyEdits(file string, edits []TextEdit) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	text := string(data)
	type span struct {
		from, to int
		text     string
	}
	spans := make([]span, 0, len(edits))
	for _, e := range edits {
		from, to := offset(text, e.Range.Start), offset(text, e.Range.End)
		if from < 0 || to < from {
			return fmt.Errorf("an edit is outside the file")
		}
		spans = append(spans, span{from, to, e.NewText})
	}
	slices.SortFunc(spans, func(a, b span) int { return b.from - a.from })
	for i, s := range spans {
		if i > 0 && s.to > spans[i-1].from {
			return fmt.Errorf("edits overlap")
		}
		text = text[:s.from] + s.text + text[s.to:]
	}
	return writeKeepingMode(file, text)
}

// offset is p's byte offset in text, its character counted in UTF-16 units; -1 if it's past the end.
func offset(text string, p Position) int {
	at := 0
	for line := 0; line < p.Line; line++ {
		i := strings.IndexByte(text[at:], '\n')
		if i < 0 {
			return -1
		}
		at += i + 1
	}
	units := 0
	for i, r := range text[at:] {
		if units >= p.Character || r == '\n' {
			return at + i
		}
		if r >= 0x10000 {
			units += 2
		} else {
			units++
		}
	}
	return len(text)
}

func writeKeepingMode(file, text string) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(file); err == nil {
		mode = st.Mode().Perm()
	}
	return os.WriteFile(file, []byte(text), mode)
}

var kinds = map[int]string{1: "file", 2: "module", 3: "namespace", 4: "package", 5: "class", 6: "method", 7: "property", 8: "field",
	9: "constructor", 10: "enum", 11: "interface", 12: "func", 13: "var", 14: "const", 15: "string", 16: "number", 17: "bool",
	18: "array", 19: "object", 20: "key", 21: "null", 22: "enum-member", 23: "struct", 24: "event", 25: "operator", 26: "type-param"}

func kindName(k int) string {
	if n, ok := kinds[k]; ok {
		return n
	}
	return "symbol"
}
