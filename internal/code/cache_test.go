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
