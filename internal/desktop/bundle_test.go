package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnpack(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "0.0.1")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	bin, err := Unpack([]byte("office 0.0.2"), "0.0.2", dir)
	if err != nil {
		t.Fatal(err)
	}
	if bin != filepath.Join(dir, "0.0.2", exeName()) {
		t.Fatalf("unpacked to %s", bin)
	}
	info, err := os.Stat(bin)
	if err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("not an executable: %v %v", info, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old version's copy is still there: %v", err)
	}
	// Again with the same office: kept as it is.
	before, _ := os.Stat(bin)
	if again, err := Unpack([]byte("office 0.0.2"), "0.0.2", dir); err != nil || again != bin {
		t.Fatalf("again: %s %v", again, err)
	}
	if after, _ := os.Stat(bin); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("rewrote an office that was already there")
	}
	// A different office under the same version replaces it.
	if _, err := Unpack([]byte("office 0.0.2, rebuilt"), "0.0.2", dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bin); string(b) != "office 0.0.2, rebuilt" {
		t.Fatalf("got %q", b)
	}
	for _, bad := range []string{"", "..", "a/b"} {
		if _, err := Unpack([]byte("x"), bad, dir); err == nil {
			t.Fatalf("unpacked under %q", bad)
		}
	}
	if _, err := Unpack(nil, "0.0.2", dir); err == nil {
		t.Fatal("unpacked nothing")
	}
}

func TestAsset(t *testing.T) {
	names := []string{
		"SHA256SUMS",
		"agent-office-darwin-arm64.tar.gz",
		"agent-office-desktop-darwin-amd64.zip",
		"agent-office-desktop-darwin-arm64.zip",
		"agent-office-linux-amd64.tar.gz",
		"agent-office-desktop-linux-amd64.tar.gz",
	}
	for _, c := range []struct {
		os, arch string
		want     int
	}{{"darwin", "arm64", 3}, {"darwin", "amd64", 2}, {"linux", "amd64", 5}, {"linux", "arm64", -1}, {"windows", "amd64", -1}} {
		if got := Asset(names, c.os, c.arch); got != c.want {
			t.Errorf("%s/%s: %d, want %d", c.os, c.arch, got, c.want)
		}
	}
}

func TestUpdatable(t *testing.T) {
	for v, want := range map[string]bool{"0.0.1": true, "1.20.3": true, "dev": false, "": false, "0.0.1-rc.1": false} {
		if got := Updatable(v, true); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
	if Updatable("0.0.1", false) {
		t.Error("a build without the office in it updates itself")
	}
}
