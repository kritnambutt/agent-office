package agentlogin

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/hive-deck/internal/providers"
)

// A CLI that prints its sign-in page and signs in when the browser comes back (a file "approve"
// appears, as the localhost callback would) or when goodcode123 is pasted.
const fakeCLI = `#!/bin/bash
case "$1" in
login)
  echo "Opening your browser to sign in…"
  echo "If it didn't open, visit https://example.com/oauth/authorize?client_id=x&state=y"
  printf "Paste code here if prompted > "
  while :; do
    if [ -f "$FAKE_DIR/approve" ]; then touch "$FAKE_DIR/in"; echo "Signed in."; exit 0; fi
    if read -t 1 code; then
      if [ "$code" = "goodcode123" ]; then touch "$FAKE_DIR/in"; echo "Signed in."; exit 0; fi
      if [ "$code" = "quit" ]; then echo "Sign-in was cancelled"; exit 1; fi
      echo "Error: invalid code"
      printf "Paste code here if prompted > "
    fi
  done;;
logout) rm -f "$FAKE_DIR/in"; exit 0;;
esac
`

func setup(t *testing.T) (*Manager, string, *changes) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakeagent")
	if err := os.WriteFile(bin, []byte(fakeCLI), 0o755); err != nil {
		t.Fatal(err)
	}
	ch := &changes{}
	m := New(Options{
		Command: func(p string) string {
			if p == "codex" {
				return bin
			}
			return ""
		},
		Dir: dir,
		Env: func() map[string]string {
			return map[string]string{"PATH": os.Getenv("PATH"), "FAKE_DIR": dir, "HOME": dir}
		},
		Changed: ch.add,
	})
	t.Cleanup(m.Close)
	return m, dir, ch
}

type changes struct {
	mu   sync.Mutex
	seen []string
}

func (c *changes) add(p string) {
	c.mu.Lock()
	c.seen = append(c.seen, p)
	c.mu.Unlock()
}

func (c *changes) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.seen...)
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func only(m *Manager) Flow {
	l := m.List()
	if len(l) != 1 {
		return Flow{}
	}
	return l[0]
}

func TestBrowserCallbackSignsIn(t *testing.T) {
	m, dir, ch := setup(t)
	if why := m.Start("codex"); why != "" {
		t.Fatal(why)
	}
	wait(t, "the link", func() bool { return only(m).URL != "" })
	if f := only(m); f.State != Running || f.URL != "https://example.com/oauth/authorize?client_id=x&state=y" {
		t.Fatalf("flow = %+v", f)
	}
	// The browser hands the sign-in back to the CLI.
	os.WriteFile(filepath.Join(dir, "approve"), nil, 0o644)
	wait(t, "done", func() bool { return only(m).State == Done })
	if _, err := os.Stat(filepath.Join(dir, "in")); err != nil {
		t.Fatal("the CLI didn't keep its sign-in")
	}
	wait(t, "the change", func() bool { return len(ch.list()) == 1 })
	if got := ch.list(); got[0] != "codex" {
		t.Fatalf("changed = %v", got)
	}
}

func TestPastedCode(t *testing.T) {
	m, dir, _ := setup(t)
	if why := m.Code("codex", "goodcode123"); why == "" {
		t.Fatal("a code before any sign-in was taken")
	}
	m.Start("codex")
	wait(t, "the link", func() bool { return only(m).URL != "" })
	if why := m.Code("codex", "bad code with spaces"); why == "" {
		t.Fatal("a code with spaces was taken")
	}
	if why := m.Code("codex", "wrongcode1"); why != "" {
		t.Fatal(why)
	}
	wait(t, "the complaint", func() bool { return only(m).Error != "" })
	if f := only(m); f.Sent || !strings.Contains(f.Error, "invalid code") || f.State != Running {
		t.Fatalf("after a wrong code: %+v", f)
	}
	m.Code("codex", "goodcode123")
	wait(t, "done", func() bool { return only(m).State == Done })
	if _, err := os.Stat(filepath.Join(dir, "in")); err != nil {
		t.Fatal("not signed in")
	}
}

func TestFailedAndCancelled(t *testing.T) {
	m, _, _ := setup(t)
	m.Start("codex")
	wait(t, "the link", func() bool { return only(m).URL != "" })
	m.Code("codex", "quit")
	wait(t, "failed", func() bool { return only(m).State == Failed })
	if f := only(m); f.Error != "Sign-in was cancelled" {
		t.Fatalf("error = %q", f.Error)
	}
	m.Start("codex")
	wait(t, "the link", func() bool { return only(m).URL != "" })
	m.Cancel("codex")
	if l := m.List(); len(l) != 0 {
		t.Fatalf("after cancel: %+v", l)
	}
}

func TestSignOutAndRefusals(t *testing.T) {
	m, dir, ch := setup(t)
	os.WriteFile(filepath.Join(dir, "in"), nil, 0o644)
	if why := m.SignOut("codex"); why != "" {
		t.Fatal(why)
	}
	if _, err := os.Stat(filepath.Join(dir, "in")); err == nil {
		t.Fatal("still signed in")
	}
	if got := ch.list(); len(got) != 1 || got[0] != "codex" {
		t.Fatalf("changed = %v", got)
	}
	if why := m.Start("claude"); !strings.Contains(why, "isn't installed") {
		t.Fatalf("no CLI: %q", why)
	}
	if why := m.Start("opencode"); !strings.Contains(why, "own terminal") {
		t.Fatalf("not one-click: %q", why)
	}
}

func TestLastWords(t *testing.T) {
	out := "\x1b[32mOpening browser\x1b[0m\r\nvisit https://x.y/z\r\nError: token exchange failed\r\nPaste code here if prompted > "
	if got := lastWords(out); got != "Error: token exchange failed" {
		t.Fatalf("lastWords = %q", got)
	}
}

// The hire dialog points at Settings › Sign-ins for exactly the providers it signs in.
func TestOneClickMatchesProviders(t *testing.T) {
	for p := range Specs {
		if !providers.OneClick[p] {
			t.Errorf("%s signs in here but providers.OneClick leaves it out", p)
		}
	}
	for p := range providers.OneClick {
		if !OneClick(p) {
			t.Errorf("providers.OneClick has %s, which has no Spec", p)
		}
	}
}
