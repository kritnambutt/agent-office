package docs

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestTitlesMatchNode(t *testing.T) {
	b, err := os.ReadFile("testdata/titles.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Titles [][2]*string `json:"titles"`
		Paths  [][2]any     `json:"paths"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	for _, tc := range v.Titles {
		got, want := Title(*tc[0]), tc[1]
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("Title(%q) = %v, Node says %v", *tc[0], show(got), show(want))
		}
	}
	for _, tc := range v.Paths {
		if got := IsDocPath(tc[0].(string)); got != tc[1].(bool) {
			t.Errorf("IsDocPath(%q) = %v", tc[0], got)
		}
	}
}

func show(s *string) string {
	if s == nil {
		return "none"
	}
	return *s
}

func TestShelf(t *testing.T) {
	dir := t.TempDir()
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Read me\n")
	write("docs/guide.md", "Guide\n=====\n")
	write("node_modules/x/README.md", "# skipped\n")
	write("notes.txt", "no")
	// Not a checkout: walked.
	l := New(dir).List()
	if len(l.Files) != 2 || l.Files[0].Path != "docs/guide.md" || *l.Files[1].Title != "Read me" {
		t.Fatalf("walked: %+v", l.Files)
	}
	// A checkout: git says, ignored files and all.
	if err := exec.Command("git", "-C", dir, "init", "-q").Run(); err != nil {
		t.Skip("no git")
	}
	write(".gitignore", "docs/\n")
	l = New(dir).List()
	if len(l.Files) != 2 || l.Files[0].Path != "node_modules/x/README.md" {
		t.Fatalf("git: %+v", l.Files)
	}
	d := New(dir)
	if txt, f := d.Read("README.md"); f != nil || txt.Text != "# Read me\n" {
		t.Fatalf("read: %+v %+v", txt, f)
	}
	if _, f := d.Read("notes.txt"); f == nil || f.Status != 415 {
		t.Fatal("only Markdown")
	}
	if _, f := d.Read("../x.md"); f == nil || f.Status != 415 {
		t.Fatal("not outside")
	}
	if _, f := d.Read("gone.md"); f == nil || f.Status != 404 {
		t.Fatalf("gone: %+v", f)
	}
}
