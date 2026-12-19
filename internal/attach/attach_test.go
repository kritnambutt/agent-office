package attach

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKeepWritesAFileNamedAfterIt(t *testing.T) {
	dir := t.TempDir()
	path, n, err := Keep(dir, "Kling 4.5 Preview [kePX].mp4", "video/mp4", strings.NewReader("movie"), 100)
	if err != nil || n != 5 {
		t.Fatalf("Keep = %q, %d, %v", path, n, err)
	}
	if filepath.Base(path) != "Kling-4.5-Preview-kePX.mp4" {
		t.Errorf("name = %q", filepath.Base(path))
	}
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		t.Errorf("%q is not in %q", path, dir)
	}
	if b, _ := os.ReadFile(path); string(b) != "movie" {
		t.Errorf("content = %q", b)
	}
	// The same name again is a file of its own.
	again, _, _ := Keep(dir, "Kling 4.5 Preview [kePX].mp4", "video/mp4", strings.NewReader("other"), 100)
	if again == path {
		t.Error("a second file with the same name overwrote the first")
	}
}

func TestKeepGivesAPastedPictureItsEnding(t *testing.T) {
	path, _, err := Keep(t.TempDir(), "", "image/png", strings.NewReader("png"), 100)
	if err != nil || filepath.Base(path) != "file.png" {
		t.Fatalf("Keep = %q, %v", path, err)
	}
}

func TestKeepRefusesAFileOverTheLimit(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Keep(dir, "big.bin", "", strings.NewReader("12345"), 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left %d entries behind", len(entries))
	}
}

func TestPruneRemovesOnlyOldOnes(t *testing.T) {
	dir := t.TempDir()
	old, _, _ := Keep(dir, "old.txt", "", strings.NewReader("a"), 10)
	fresh, _, _ := Keep(dir, "new.txt", "", strings.NewReader("b"), 10)
	long := time.Now().Add(-2 * KeepFor)
	if err := os.Chtimes(filepath.Dir(old), long, long); err != nil {
		t.Fatal(err)
	}
	Prune(dir, time.Now().Add(-KeepFor))
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("the old file is still there")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("the new file went too")
	}
}
