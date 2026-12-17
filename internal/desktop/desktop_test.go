//go:build !windows

package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeOffice is an agent-office that says it's ready on the port it was given, then either dies
// (once, the first time, when `crash` is there) or waits to be stopped and notes how it was.
const fakeOffice = `#!/bin/sh
dir=$(dirname "$0")
[ "$AGENT_OFFICE_DESKTOP" = 1 ] || exit 3
echo "starting $*"
echo "agent-office desktop ready: http://127.0.0.1:$4/harness"
if [ -f "$dir/crash" ]; then rm "$dir/crash"; exit 1; fi
trap 'echo interrupted > "$dir/how"; exit 0' INT
trap 'echo terminated > "$dir/how"; exit 0' TERM
while :; do sleep 0.05; done
`

func fake(t *testing.T) string {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agent-office")
	if err := os.WriteFile(bin, []byte(fakeOffice), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

type seen struct {
	mu    sync.Mutex
	ready []string
	down  []string
}

func (s *seen) urls() []string { s.mu.Lock(); defer s.mu.Unlock(); return slices.Clone(s.ready) }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("no %s", what)
}

func start(t *testing.T, bin string, s *seen) *Office {
	var log strings.Builder
	var logMu sync.Mutex
	d, err := Start(Options{
		Binary: bin,
		Env:    os.Environ(),
		Ready:  func(url string) { s.mu.Lock(); s.ready = append(s.ready, url); s.mu.Unlock() },
		Down:   func(why string) { s.mu.Lock(); s.down = append(s.down, why); s.mu.Unlock() },
		Log:    writerFunc(func(b []byte) { logMu.Lock(); log.Write(b); logMu.Unlock() }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type writerFunc func([]byte)

func (f writerFunc) Write(b []byte) (int, error) { f(b); return len(b), nil }

func TestStartAndStop(t *testing.T) {
	bin := fake(t)
	s := &seen{}
	d := start(t, bin, s)
	waitFor(t, "ready", func() bool { return len(s.urls()) == 1 })
	if u := s.urls()[0]; !strings.HasPrefix(u, "http://127.0.0.1:") || !strings.HasSuffix(u, "/harness") {
		t.Fatalf("url %q", u)
	}
	d.Stop(5 * time.Second)
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(bin), "how"))
	if strings.TrimSpace(string(b)) != "interrupted" {
		t.Fatalf("stopped by %q, not Ctrl+C", b)
	}
	if len(s.down) != 0 {
		t.Fatalf("a stop it was asked for reported as a crash: %v", s.down)
	}
}

func TestHandover(t *testing.T) {
	bin := fake(t)
	s := &seen{}
	d := start(t, bin, s)
	waitFor(t, "ready", func() bool { return len(s.urls()) == 1 })
	d.Handover(5 * time.Second)
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(bin), "how"))
	if strings.TrimSpace(string(b)) != "terminated" {
		t.Fatalf("handed over by %q, not a plain kill", b)
	}
}

func TestRestartsAfterACrash(t *testing.T) {
	bin := fake(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "crash"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s := &seen{}
	d := start(t, bin, s)
	defer d.Stop(5 * time.Second)
	waitFor(t, "a second start", func() bool { return len(s.urls()) == 2 })
	s.mu.Lock()
	down := slices.Clone(s.down)
	s.mu.Unlock()
	if len(down) != 1 || !strings.Contains(down[0], "exit status 1") {
		t.Fatalf("down %v", down)
	}
}

func TestEnv(t *testing.T) {
	got := mergeEnv([]string{"PATH=/usr/bin", "HOME=/h", "SHLVL=1"}, parseEnv([]byte("PATH=/opt/homebrew/bin:/usr/bin\x00NVM_DIR=/n\x00_=/usr/bin/env\x00multi=a\nb\x00")))
	want := []string{"PATH=/opt/homebrew/bin:/usr/bin", "HOME=/h", "NVM_DIR=/n", "multi=a\nb"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if env := withoutKey([]string{Env + "=0", "A=1"}, Env); !slices.Equal(env, []string{"A=1"}) {
		t.Fatalf("withoutKey %q", env)
	}
}

func TestBinaryOnPath(t *testing.T) {
	bin := fake(t)
	if got := Binary([]string{"PATH=/nowhere:" + filepath.Dir(bin)}); got != bin {
		t.Fatalf("got %q", got)
	}
	if got := Binary([]string{"PATH=/nowhere"}); got != "" {
		t.Fatalf("found %q", got)
	}
}
