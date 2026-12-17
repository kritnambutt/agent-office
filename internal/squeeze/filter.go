// Package squeeze cuts a command's output down to what an agent needs before it reaches the
// agent's context: a passing test run is one line, an install loses its progress bars, a long log
// keeps its end. What it cut is kept so the agent can ask for all of it (squeeze --full). The
// filters are RTK's (filters/rtk, Apache-2.0, see its NOTICE) and a few of the office's own
// (filters/office); this file is a Go port of RTK's src/core/toml_filter.rs.
package squeeze

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

//go:embed filters/office/*.toml filters/rtk/*.toml
var builtin embed.FS

// Filter is one compiled filter. Apply runs its stages in RTK's order: strip_ansi, replace,
// match_output, strip or keep lines, group_by_file (the office's own, not RTK's),
// truncate_lines_at, head/tail_lines, max_lines, on_empty.
type Filter struct {
	Name, Description string
	// Stderr: the command's stderr is filtered with its stdout (otherwise it goes straight through).
	Stderr bool

	match, exclude *regexp.Regexp
	stripANSI      bool
	replace        []replaceRule
	matchOutput    []outputRule
	strip, keep    []*regexp.Regexp
	groupBy        *regexp.Regexp
	truncateAt     int
	head, tail     int
	maxLines       int
	onEmpty        *string
	tests          []Test
}

// Test is one of a filter file's own tests: Apply(Input) must be Expected, give or take the
// newlines at the end.
type Test struct{ Name, Input, Expected string }

type replaceRule struct {
	pattern     *regexp.Regexp
	replacement string
}

type outputRule struct {
	pattern, unless *regexp.Regexp
	message         string
}

// def is a filter as a file has it.
type def struct {
	Description        string `toml:"description"`
	MatchCommand       string `toml:"match_command"`
	ExcludeCommand     string `toml:"exclude_command"`
	StripANSI          bool   `toml:"strip_ansi"`
	FilterStderr       bool   `toml:"filter_stderr"`
	Replace            []struct{ Pattern, Replacement string }
	MatchOutput        []struct{ Pattern, Message, Unless string } `toml:"match_output"`
	StripLinesMatching []string                                    `toml:"strip_lines_matching"`
	KeepLinesMatching  []string                                    `toml:"keep_lines_matching"`
	// GroupByFile is the office's own stage: lines it matches go under their file, one heading a
	// file with how many lines it has, in the order the files first came. It must name two groups,
	// file and rest (what's said of the file).
	GroupByFile     string  `toml:"group_by_file"`
	TruncateLinesAt int     `toml:"truncate_lines_at"`
	HeadLines       int     `toml:"head_lines"`
	TailLines       int     `toml:"tail_lines"`
	MaxLines        int     `toml:"max_lines"`
	OnEmpty         *string `toml:"on_empty"`
}

type file struct {
	SchemaVersion int               `toml:"schema_version"`
	Filters       map[string]def    `toml:"filters"`
	Tests         map[string][]Test `toml:"tests"`
}

// Builtin is the filters the office comes with: its own, then RTK's, each lot by file name. The
// first that matches a command is the one used.
func Builtin() ([]*Filter, error) {
	var out []*Filter
	for _, dir := range []string{"filters/office", "filters/rtk"} {
		names, err := fs.Glob(builtin, dir+"/*.toml")
		if err != nil {
			return nil, err
		}
		slices.Sort(names)
		for _, name := range names {
			b, err := builtin.ReadFile(name)
			if err != nil {
				return nil, err
			}
			fs, err := Parse(string(b))
			if err != nil {
				return nil, fmt.Errorf("%s: %v", path.Base(name), err)
			}
			out = append(out, fs...)
		}
	}
	return out, nil
}

// Parse is the filters of one file, sorted by name, with their tests.
func Parse(text string) ([]*Filter, error) {
	var f file
	md, err := toml.Decode(strings.TrimPrefix(text, "\ufeff"), &f)
	if err != nil {
		return nil, err
	}
	if f.SchemaVersion != 0 && f.SchemaVersion != 1 {
		return nil, fmt.Errorf("schema_version %d is not 1", f.SchemaVersion)
	}
	if left := md.Undecoded(); len(left) > 0 {
		return nil, fmt.Errorf("unknown field %s", left[0])
	}
	names := make([]string, 0, len(f.Filters))
	for name := range f.Filters {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]*Filter, 0, len(names))
	for _, name := range names {
		c, err := compile(name, f.Filters[name])
		if err != nil {
			return nil, fmt.Errorf("filter %s: %v", name, err)
		}
		c.tests = f.Tests[name]
		out = append(out, c)
	}
	for name := range f.Tests {
		if _, ok := f.Filters[name]; !ok {
			return nil, fmt.Errorf("tests for %s, which isn't a filter", name)
		}
	}
	return out, nil
}

func compile(name string, d def) (*Filter, error) {
	if len(d.StripLinesMatching) > 0 && len(d.KeepLinesMatching) > 0 {
		return nil, fmt.Errorf("strip_lines_matching and keep_lines_matching are mutually exclusive")
	}
	if d.MatchCommand == "" {
		return nil, fmt.Errorf("no match_command")
	}
	f := &Filter{Name: name, Description: d.Description, Stderr: d.FilterStderr, stripANSI: d.StripANSI,
		truncateAt: d.TruncateLinesAt, head: d.HeadLines, tail: d.TailLines, maxLines: d.MaxLines, onEmpty: d.OnEmpty}
	var err error
	if f.match, err = regexp.Compile(d.MatchCommand); err != nil {
		return nil, fmt.Errorf("match_command: %v", err)
	}
	if d.ExcludeCommand != "" {
		if f.exclude, err = regexp.Compile(d.ExcludeCommand); err != nil {
			return nil, fmt.Errorf("exclude_command: %v", err)
		}
	}
	for _, r := range d.Replace {
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("replace: %v", err)
		}
		f.replace = append(f.replace, replaceRule{re, r.Replacement})
	}
	for _, r := range d.MatchOutput {
		rule := outputRule{message: r.Message}
		if rule.pattern, err = regexp.Compile(r.Pattern); err != nil {
			return nil, fmt.Errorf("match_output: %v", err)
		}
		if r.Unless != "" {
			if rule.unless, err = regexp.Compile(r.Unless); err != nil {
				return nil, fmt.Errorf("match_output unless: %v", err)
			}
		}
		f.matchOutput = append(f.matchOutput, rule)
	}
	if f.strip, err = compileAll(d.StripLinesMatching); err != nil {
		return nil, fmt.Errorf("strip_lines_matching: %v", err)
	}
	if f.keep, err = compileAll(d.KeepLinesMatching); err != nil {
		return nil, fmt.Errorf("keep_lines_matching: %v", err)
	}
	if d.GroupByFile != "" {
		if f.groupBy, err = regexp.Compile(d.GroupByFile); err != nil {
			return nil, fmt.Errorf("group_by_file: %v", err)
		}
		if f.groupBy.SubexpIndex("file") < 0 || f.groupBy.SubexpIndex("rest") < 0 {
			return nil, fmt.Errorf("group_by_file names no (?P<file>…) and (?P<rest>…)")
		}
	}
	return f, nil
}

// group puts the lines re matches under their file, where its file's first line was; the rest stay
// where they are.
func group(re *regexp.Regexp, lines []string) []string {
	fi, ri := re.SubexpIndex("file"), re.SubexpIndex("rest")
	// slots is the output in order: a line as it is, or a file's place (file set).
	type slot struct{ line, file string }
	var slots []slot
	byFile := map[string][]string{}
	count := map[string]int{}
	last := "" // the file of the line before, while what follows goes on under it
	for _, l := range lines {
		m := re.FindStringSubmatch(l)
		if m == nil || m[fi] == "" {
			// An indented line straight after one of a file's (the rest of a compiler's message)
			// goes with it.
			if last != "" && strings.TrimSpace(l) != "" && (l[0] == ' ' || l[0] == '\t') {
				byFile[last] = append(byFile[last], "    "+strings.TrimSpace(l))
				continue
			}
			last = ""
			slots = append(slots, slot{line: l})
			continue
		}
		last = m[fi]
		count[last]++
		if _, ok := byFile[m[fi]]; !ok {
			slots = append(slots, slot{file: m[fi]})
		}
		byFile[m[fi]] = append(byFile[m[fi]], "  "+strings.TrimSpace(m[ri]))
	}
	out := make([]string, 0, len(lines)+len(byFile))
	for _, sl := range slots {
		if sl.file == "" {
			out = append(out, sl.line)
			continue
		}
		out = append(out, fmt.Sprintf("%s (%d)", sl.file, count[sl.file]))
		out = append(out, byFile[sl.file]...)
	}
	return out
}

func compileAll(patterns []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, re)
	}
	return out, nil
}

// Matches: f is for this command line.
func (f *Filter) Matches(command string) bool {
	return f.match.MatchString(command) && (f.exclude == nil || !f.exclude.MatchString(command))
}

// Tests is the filter's own tests, from its file.
func (f *Filter) Tests() []Test { return f.tests }

// Find is the first of filters for command, or nil.
func Find(filters []*Filter, command string) *Filter {
	for _, f := range filters {
		if f.Matches(command) {
			return f
		}
	}
	return nil
}

// ansi is what RTK's strip_ansi takes out: CSI sequences.
var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// Apply is out as f leaves it, and whether it dropped anything an agent might want back (a cut
// line, lines past a limit, all of it for a match_output message): stripping lines a filter calls
// noise isn't a loss.
func (f *Filter) Apply(out string) (string, bool) {
	lines := splitLines(out)
	if f.stripANSI {
		for i, l := range lines {
			lines[i] = ansi.ReplaceAllString(l, "")
		}
	}
	for i, l := range lines {
		for _, r := range f.replace {
			l = r.pattern.ReplaceAllString(l, r.replacement)
		}
		lines[i] = l
	}
	if len(f.matchOutput) > 0 {
		blob := strings.Join(lines, "\n")
		for _, r := range f.matchOutput {
			if r.pattern.MatchString(blob) && (r.unless == nil || !r.unless.MatchString(blob)) {
				return r.message, true
			}
		}
	}
	if len(f.strip) > 0 {
		lines = slices.DeleteFunc(lines, func(l string) bool { return anyMatch(f.strip, l) })
	} else if len(f.keep) > 0 {
		lines = slices.DeleteFunc(lines, func(l string) bool { return !anyMatch(f.keep, l) })
	}
	if f.groupBy != nil {
		lines = group(f.groupBy, lines)
	}
	lost := false
	if f.truncateAt > 0 {
		for i, l := range lines {
			if t := truncate(l, f.truncateAt); t != l {
				lines[i], lost = t, true
			}
		}
	}
	total := len(lines)
	switch {
	case f.head > 0 && f.tail > 0:
		if total > f.head+f.tail {
			kept := append(slices.Clone(lines[:f.head]), fmt.Sprintf("... (%d lines omitted)", total-f.head-f.tail))
			lines, lost = append(kept, lines[total-f.tail:]...), true
		}
	case f.head > 0:
		if total > f.head {
			lines, lost = append(lines[:f.head:f.head], fmt.Sprintf("... (%d lines omitted)", total-f.head)), true
		}
	case f.tail > 0:
		if total > f.tail {
			lines, lost = append([]string{fmt.Sprintf("... (%d lines omitted)", total-f.tail)}, lines[total-f.tail:]...), true
		}
	}
	if f.maxLines > 0 && len(lines) > f.maxLines {
		dropped := len(lines) - f.maxLines
		lines, lost = append(lines[:f.maxLines:f.maxLines], fmt.Sprintf("... (%d lines truncated)", dropped)), true
	}
	result := strings.Join(lines, "\n")
	if strings.TrimSpace(result) == "" && f.onEmpty != nil {
		return *f.onEmpty, false
	}
	return result, lost
}

// splitLines is s's lines as Rust's str::lines has them: split at \n, a \r before it dropped, no
// empty last line for a trailing newline.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

func anyMatch(res []*regexp.Regexp, s string) bool {
	for _, re := range res {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// truncate is s cut to max characters, the last three of them "...".
func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	if max < 3 {
		return "..."
	}
	r := []rune(s)
	return string(r[:max-3]) + "..."
}
