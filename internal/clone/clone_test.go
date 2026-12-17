package clone

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func TestMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/clone.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Output   string                  `json:"output"`
		Progress *protocol.CloneProgress `json:"progress"`
		Why      string                  `json:"why"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := ParseProgress(c.Output); !reflect.DeepEqual(got, c.Progress) {
			g, _ := json.Marshal(got)
			w, _ := json.Marshal(c.Progress)
			t.Errorf("ParseProgress(%q) = %s, want %s", c.Output, g, w)
		}
		if got := WhyFailed(c.Output); got != c.Why {
			t.Errorf("WhyFailed(%q) = %q, want %q", c.Output, got, c.Why)
		}
	}
}

// fakeGh puts a gh on PATH that runs script.
func fakeGh(t *testing.T, script string) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCloneRuns(t *testing.T) {
	fakeGh(t, `printf "Cloning into 'app'...\n" >&2; sleep 0.3; printf "Receiving objects:  50%% (1/2)\r" >&2; sleep 0.5; mkdir -p "$4"; exit 0`)
	dir := t.TempDir()
	changed := make(chan struct{}, 10)
	r, why := Start("o/app", filepath.Join(dir, "app"), filepath.Join(dir, "clone.log"), Options{Tick: 50 * time.Millisecond, Changed: func() { changed <- struct{}{} }})
	if why != "" {
		t.Fatal(why)
	}
	end := r.Wait()
	if end.Stopped != "" || end.Code == nil || *end.Code != 0 {
		t.Fatalf("end: %+v", end)
	}
	if len(changed) == 0 {
		t.Fatal("never heard of its progress")
	}
	if !strings.Contains(end.Output, "Receiving objects") {
		t.Fatalf("output: %q", end.Output)
	}
}

func TestStalledCloneStops(t *testing.T) {
	fakeGh(t, `echo "Cloning into 'app'..." >&2; sleep 30`)
	dir := t.TempDir()
	r, why := Start("o/app", filepath.Join(dir, "app"), filepath.Join(dir, "clone.log"), Options{Tick: 20 * time.Millisecond, Stall: 200 * time.Millisecond})
	if why != "" {
		t.Fatal(why)
	}
	done := make(chan End)
	go func() { done <- r.Wait() }()
	select {
	case end := <-done:
		if !strings.HasPrefix(end.Stopped, "Cloning stalled: nothing new from GitHub in 1 minute.") {
			t.Fatalf("stopped: %q", end.Stopped)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stalled clone kept going")
	}
}

func TestStopAndRelease(t *testing.T) {
	fakeGh(t, `sleep 30`)
	dir := t.TempDir()
	r, _ := Start("o/app", filepath.Join(dir, "app"), filepath.Join(dir, "a.log"), Options{})
	r.Stop("ada stopped the clone")
	if end := r.Wait(); end.Stopped != "ada stopped the clone" {
		t.Fatalf("end: %+v", end)
	}
	// One released goes on, for the next office: it can pick it up by its pid.
	r2, _ := Start("o/app", filepath.Join(dir, "app"), filepath.Join(dir, "b.log"), Options{})
	r2.Release()
	if !alive(r2.Pid) {
		t.Fatal("a released clone stopped")
	}
	signalGroup(r2.Pid, sigKill)
}

func TestNoGh(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	if _, why := Start("o/app", filepath.Join(dir, "app"), filepath.Join(dir, "a.log"), Options{}); why != "The GitHub CLI (gh) isn't installed on the office's machine" {
		t.Fatalf("why: %q", why)
	}
}
