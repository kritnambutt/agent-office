package squeeze

import (
	"strings"
	"testing"
)

// Every filter's own tests (RTK's come with theirs) pass on the Go port.
func TestTheFiltersPassTheirOwnTests(t *testing.T) {
	filters, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) < 60 {
		t.Fatalf("only %d filters", len(filters))
	}
	seen := map[string]bool{}
	for _, f := range filters {
		if seen[f.Name] {
			t.Errorf("two filters are called %s", f.Name)
		}
		seen[f.Name] = true
		if len(f.Tests()) == 0 {
			t.Errorf("%s has no tests", f.Name)
		}
		for _, c := range f.Tests() {
			got, _ := f.Apply(c.Input)
			if strings.TrimRight(got, "\n") != strings.TrimRight(c.Expected, "\n") {
				t.Errorf("%s / %s:\n got: %q\nwant: %q", f.Name, c.Name, got, c.Expected)
			}
		}
	}
}

func TestTheStagesRunInRTKsOrder(t *testing.T) {
	fs, err := Parse(`
[filters.x]
match_command = "^x\\b"
strip_ansi = true
replace = [{ pattern = "secret=\\S+", replacement = "secret=***" }]
strip_lines_matching = ["^debug"]
truncate_lines_at = 12
tail_lines = 2
`)
	if err != nil {
		t.Fatal(err)
	}
	f := fs[0]
	got, lost := f.Apply("\x1b[31mdebug a\x1b[0m\none\ntwo secret=abc\nthree is a long line\n")
	if want := "... (1 lines omitted)\ntwo secre...\nthree is ..."; got != want || !lost {
		t.Fatalf("got %q %v", got, lost)
	}
	if got, lost := f.Apply("debug only\n"); got != "" || lost {
		t.Fatalf("stripped to nothing: %q %v", got, lost)
	}
	if !f.Matches("x --flag") || f.Matches("xx") {
		t.Fatal("match_command")
	}
}

func TestMatchOutputAndOnEmpty(t *testing.T) {
	fs, err := Parse(`
[filters.y]
match_command = "^y"
match_output = [{ pattern = "all good", message = "y: ok", unless = "warning" }]
on_empty = "y: nothing"
max_lines = 2
`)
	if err != nil {
		t.Fatal(err)
	}
	f := fs[0]
	if got, lost := f.Apply("a\nall good\n"); got != "y: ok" || !lost {
		t.Fatalf("match_output: %q", got)
	}
	if got, _ := f.Apply("warning\nall good\nc\n"); got != "warning\nall good\n... (1 lines truncated)" {
		t.Fatalf("unless: %q", got)
	}
	if got, lost := f.Apply("\n"); got != "y: nothing" || lost {
		t.Fatalf("on_empty: %q", got)
	}
}

func TestABadFileSaysWhy(t *testing.T) {
	for _, text := range []string{
		"[filters.a]\nmatch_command = \"(\"\n",
		"[filters.a]\nmatch_command = \"a\"\nstrip_lines_matching = [\"x\"]\nkeep_lines_matching = [\"y\"]\n",
		"[filters.a]\nmatch_command = \"a\"\nmax_line = 3\n",
		"schema_version = 2\n[filters.a]\nmatch_command = \"a\"\n",
		"[filters.a]\nmatch_command = \"a\"\n[[tests.b]]\nname = \"n\"\ninput = \"\"\nexpected = \"\"\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("no error for %q", text)
		}
	}
}
