package code

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnOutlineOfAnUnchangedFileComesFromTheCache(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"a.go": "package m\n\nfunc New() {}\n"})
	cache := &Cache{Dir: filepath.Join(t.TempDir(), "code-cache")}
	file := filepath.Join(root, "a.go")
	text, _ := os.ReadFile(file)
	cache.put(cache.key(file, text), []DocumentSymbol{{Name: "New", Kind: 12, Range: Range{Start: Position{Line: 2}, End: Position{Line: 2}}}})

	// A pool with no servers in it: the outline comes from the cache alone, as after a restart.
	pool := NewPool()
	defer pool.Close()
	tools := Tools{Pool: pool, Root: root, Cache: &Cache{Dir: cache.Dir}}
	if got := ask(t, tools, Request{Tool: "outline", File: "a.go"}); got != "a.go\nfunc New L3-3" {
		t.Fatalf("outline:\n%s", got)
	}
	if pool.Running() != 0 {
		t.Fatalf("%d servers started for a cached outline", pool.Running())
	}

	// A change to the file is a new key: the old symbols aren't given for it.
	write(t, root, map[string]string{"a.go": "package m\n\nfunc Old() {}\n"})
	text, _ = os.ReadFile(file)
	if _, ok := cache.get(cache.key(file, text)); ok {
		t.Fatal("the cache gave symbols for a file that changed")
	}
}

func TestTheCacheTrimsItsOldestHalf(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	for i := range 10 {
		c.put(fmt.Sprintf("ff%02d", i), nil)
	}
	c.trim(6)
	entries, _ := os.ReadDir(c.Dir)
	if len(entries) != 3 {
		t.Fatalf("%d entries after a trim to half of 6", len(entries))
	}
}

func TestTheWalkFollowsGitignore(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		".gitignore":          "# generated\n*.gen.go\n/out/\ntmp\n!keep.gen.go\ndocs/**/draft.go\n",
		"a.go":                "",
		"x.gen.go":            "",
		"keep.gen.go":         "",
		"out/b.go":            "",
		"lib/out/c.go":        "",
		"lib/tmp/d.go":        "",
		"lib/.gitignore":      "secret.go\n",
		"lib/secret.go":       "",
		"secret.go":           "",
		"docs/a/b/draft.go":   "",
		"docs/final.go":       "",
		"node_modules/m/e.go": "",
	})
	var got []string
	walkProject(root, 1000, true, func(p string, _ os.DirEntry) error {
		r, _ := filepath.Rel(root, p)
		got = append(got, filepath.ToSlash(r))
		return nil
	})
	want := ".gitignore a.go docs/final.go keep.gen.go lib/.gitignore lib/out/c.go secret.go"
	if strings.Join(got, " ") != want {
		t.Fatalf("walked %v, want %s", got, want)
	}
}

func TestReadRangeGrepAndTheirLimits(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		".gitignore":    "gen/\n",
		"a.go":          "package m\n\nfunc New() {}\n\nfunc Old() {}\n",
		"src/b.ts":      "export function New() {}\n",
		"gen/c.go":      "func New() {}\n",
		"bin.dat":       "New\x00\x01",
		"docs/notes.md": "New ideas\n",
	})
	tools := Tools{Root: root}
	if got := ask(t, tools, Request{Tool: "read_range", File: "a.go", Start: 3, End: 4}); got != "a.go L3-4 of 5\n3  func New() {}\n4  " {
		t.Fatalf("read_range:\n%q", got)
	}
	if got := ask(t, tools, Request{Tool: "read_range", File: "a.go"}); !strings.HasPrefix(got, "a.go L1-5 of 5\n1  package m") {
		t.Fatalf("read_range from the top:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "grep", Pattern: `New\(\)`}); got != "2 matches in 2 files\na.go:3: func New() {}\nsrc/b.ts:1: export function New() {}" {
		t.Fatalf("grep:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "grep", Pattern: `New`, Glob: "src/**/*.ts"}); got != "1 match in 1 file\nsrc/b.ts:1: export function New() {}" {
		t.Fatalf("grep with a glob:\n%s", got)
	}
	if got := ask(t, tools, Request{Tool: "grep", Pattern: `New`, File: "docs"}); got != "1 match in 1 file\ndocs/notes.md:1: New ideas" {
		t.Fatalf("grep in a folder:\n%s", got)
	}
	var many strings.Builder
	for i := range 300 {
		fmt.Fprintf(&many, "hit %d\n", i)
	}
	write(t, root, map[string]string{"many.txt": many.String()})
	if got := ask(t, tools, Request{Tool: "grep", Pattern: `^hit`}); !strings.HasPrefix(got, "The first 200 matches") || strings.Count(got, "\n") != 200 {
		t.Fatalf("grep past its limit: %d lines", strings.Count(got, "\n"))
	}
	if _, err := tools.Run(t.Context(), Request{Tool: "grep", Pattern: "("}); err == nil {
		t.Fatal("a bad pattern ran")
	}
}

func TestLocationsReadEveryShapeAServerAnswers(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{`null`, ""},
		{`{"uri":"file:///a.go","range":{"start":{"line":3,"character":0},"end":{"line":3,"character":4}}}`, "file:///a.go:3"},
		{`[{"uri":"file:///a.go","range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}}},{"uri":"file:///b.go","range":{"start":{"line":2,"character":0},"end":{"line":2,"character":0}}}]`, "file:///a.go:1 file:///b.go:2"},
		{`[{"targetUri":"file:///c.go","targetRange":{"start":{"line":0,"character":0},"end":{"line":9,"character":0}},"targetSelectionRange":{"start":{"line":5,"character":0},"end":{"line":5,"character":3}}}]`, "file:///c.go:5"},
	} {
		var got []string
		for _, l := range locations([]byte(c.raw)) {
			got = append(got, fmt.Sprintf("%s:%d", l.URI, l.Range.Start.Line))
		}
		if strings.Join(got, " ") != c.want {
			t.Fatalf("%s: %v", c.raw, got)
		}
	}
}

func TestSparedWeighsWhatTheAgentWouldHaveRead(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Repeat("a", 1000)), 0o644)
	os.WriteFile(filepath.Join(root, "b.go"), []byte(strings.Repeat("b", 300)), 0o644)
	if n := Spared(root, Request{Tool: "outline", File: "a.go"}, "x"); n != 1000 {
		t.Fatalf("outline %d", n)
	}
	refs := "2 references to New (a.go:L3-4 func New)\na.go:12: New()\nb.go:4: New()\n"
	if n := Spared(root, Request{Tool: "refs", Symbol: "New"}, refs); n != 1300 {
		t.Fatalf("refs %d", n)
	}
	if n := Spared(root, Request{Tool: "grep", Pattern: "x"}, "a.go:1: x"); n != 0 {
		t.Fatalf("grep %d", n)
	}
	if n := Spared(root, Request{Tool: "outline", File: "gone.go"}, ""); n != 0 {
		t.Fatalf("gone %d", n)
	}
}
