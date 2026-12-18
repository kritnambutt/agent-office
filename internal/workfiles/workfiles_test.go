package workfiles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"src", ".git", "node_modules", ".agent-office"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "README.md"), []byte("hi"), 0o644)
	os.WriteFile(filepath.Join(root, "src", "a.ts"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, ".git", "config"), []byte("secret"), 0o644)
	return root
}

func TestList(t *testing.T) {
	root := tree(t)
	f, err := List(root, "")
	if err != nil || len(f.Entries) != 2 || f.Entries[0].Name != "src" || !f.Entries[0].Dir || f.Entries[1].Name != "README.md" || f.Entries[1].Size != 2 {
		t.Fatalf("root = %+v %v", f, err)
	}
	if f, err := List(root, "/src/../src"); err != nil || f.Path != "src" || len(f.Entries) != 1 {
		t.Fatalf("src = %+v %v", f, err)
	}
}

func TestNothingOutside(t *testing.T) {
	root := tree(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644)
	os.Symlink(outside, filepath.Join(root, "link"))
	for _, rel := range []string{".git/config", "link/secret", "src/../.git", ".agent-office"} {
		if _, _, err := Resolve(root, rel); !errors.Is(err, ErrOutside) {
			t.Errorf("%s: %v", rel, err)
		}
	}
	// ".." can't climb past the folder: it stays at its top.
	if full, clean, err := Resolve(root, "../../README.md"); err != nil || clean != "README.md" || filepath.Base(full) != "README.md" {
		t.Errorf("climb: %s %s %v", full, clean, err)
	}
	if _, _, err := Resolve(root, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestSave(t *testing.T) {
	root := tree(t)
	got, err := Save(root, "src", "photo.jpg", []byte("1"))
	if err != nil || got != "src/photo.jpg" {
		t.Fatalf("save = %q %v", got, err)
	}
	if got, _ := Save(root, "src", "photo.jpg", []byte("2")); got != "src/photo 2.jpg" {
		t.Fatalf("second = %q", got)
	}
	if got, _ := Save(root, "", "../../etc/passwd", []byte("3")); got != "passwd" {
		t.Fatalf("climbing name = %q", got)
	}
	if _, err := Save(root, ".git", "hooks", []byte("4")); !errors.Is(err, ErrOutside) {
		t.Fatalf("into .git = %v", err)
	}
	for _, bad := range []string{"", "...", "/", "node_modules"} {
		if _, err := Save(root, "", bad, []byte("5")); !errors.Is(err, ErrName) {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	if SafeName(".env") != "env" || Type("a.PNG") != "image/png" || Type("x.svg") != "text/plain; charset=utf-8" || Type("x.html") != "text/plain; charset=utf-8" {
		t.Error("names or types")
	}
}
