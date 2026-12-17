package upgrade

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/hive-deck/internal/protocol"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestFindAppDirAcrossRename(t *testing.T) {
	for _, name := range []string{"hive-deck", "agent-office"} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"`+name+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := FindAppDir(filepath.Join(root, "dist", "go", "agent-office")); got != root {
			t.Errorf("%s: got %q, want %q", name, got, root)
		}
	}
}

// An office on an older commit sees what's new upstream, builds it beside itself, swaps it in and restarts.
func TestUpgrade(t *testing.T) {
	root := t.TempDir()
	upstream := filepath.Join(root, "upstream")
	_ = os.MkdirAll(upstream, 0o755)
	git(t, upstream, "init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(upstream, "package.json"), []byte(`{"name":"agent-office"}`), 0o644)
	git(t, upstream, "add", ".")
	git(t, upstream, "commit", "-qm", "first")
	install := filepath.Join(root, "install")
	git(t, root, "clone", "-q", upstream, install)
	_ = os.WriteFile(filepath.Join(upstream, "NEW"), []byte("new"), 0o644)
	git(t, upstream, "add", ".")
	git(t, upstream, "commit", "-qm", "second")
	_ = os.MkdirAll(filepath.Join(install, "dist"), 0o755)
	_ = os.WriteFile(filepath.Join(install, "dist", "OLD"), nil, 0o644)

	states := make(chan protocol.UpgradeState, 64)
	restarted := make(chan struct{})
	u := New(install, true, func(s protocol.UpgradeState) { states <- s }, func() { close(restarted) })
	defer u.Stop()
	u.build = func(dir string) error {
		for _, f := range []string{"dist/go/agent-office", "dist/public/index.html"} {
			_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
			if err := os.WriteFile(filepath.Join(dir, f), []byte("built"), 0o755); err != nil {
				return err
			}
		}
		return nil
	}
	if s := u.State(); !s.Available || s.Current == nil || s.Current.Subject != "first" {
		t.Fatalf("state: %+v", s)
	}
	u.Check()
	if s := u.State(); s.Latest == nil || s.Latest.Subject != "second" || s.Behind == nil || *s.Behind != 1 || len(s.Changes) != 1 {
		t.Fatalf("after a check: %+v", s)
	}
	if err := u.Start("ada"); err != "" {
		t.Fatal(err)
	}
	select {
	case <-restarted:
	case <-time.After(20 * time.Second):
		t.Fatalf("never restarted: %+v", u.State())
	}
	if _, err := os.Stat(filepath.Join(install, "NEW")); err != nil {
		t.Fatal("the new commit isn't checked out")
	}
	if _, err := os.Stat(filepath.Join(install, "dist", "go", "agent-office")); err != nil {
		t.Fatal("the new build isn't swapped in")
	}
	if s := u.State(); s.Phase != "restarting" || s.By == nil || *s.By != "ada" {
		t.Fatalf("at the end: %+v", s)
	}
	if err := u.Start("bob"); err != "An upgrade is already running" {
		t.Fatalf("again: %q", err)
	}
}

func TestNotInstalled(t *testing.T) {
	u := New("", true, func(protocol.UpgradeState) {}, func() {})
	if s := u.State(); s.Available || s.Phase != "idle" {
		t.Fatalf("%+v", s)
	}
	if err := u.Start("ada"); !strings.Contains(err, "can't upgrade itself") {
		t.Fatal(err)
	}
}
