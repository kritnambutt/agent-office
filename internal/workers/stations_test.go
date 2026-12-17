//go:build !windows

package workers

import (
	"os"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/pty"
)

// Asking a board agent hires it there with its brief ahead of the request; asking again types into
// its session; a desk has no agent to ask.
func TestBoardAgents(t *testing.T) {
	e := setup(t)
	onPath(t, "claude", "#!/bin/sh\ncase \"$*\" in *\"You're the Queue agent\"*\"Queue a fix\"*) printf 'BRIEFED\\r\\n' ;; esac\nexec cat\n")
	rec := &recorder{}
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host, HookURL: "http://127.0.0.1:4999"})
	m.Start()
	defer m.Shutdown(false)
	if _, _, err := m.Station("desk-1", "ada", "hi", ""); err != "There is no agent to ask there" {
		t.Fatalf("a desk: %q", err)
	}
	if _, _, err := m.Station("station-queue", "ada", " \r\n ", ""); err != "Empty prompt" {
		t.Fatalf("empty: %q", err)
	}
	if _, err := m.Spawn(Hire{DeskID: "station-queue", By: "ada"}); err != "Tell the board agent what to do" {
		t.Fatalf("hired with nothing to do: %q", err)
	}
	info, hired, err := m.Station("station-queue", "ada", "Queue a fix for the docs", "")
	if err != "" || !hired || info.Name != "Queue agent" || info.Color != stationAgents["queue"].Color {
		t.Fatalf("hire: %+v %v %q", info, hired, err)
	}
	waitFor(t, "its brief", func() bool { return strings.Contains(rec.screenText(info.Id), "BRIEFED") })
	again, hired, err := m.Station("station-queue", "bob", "And the tests", "")
	if err != "" || hired || again.Id != info.Id {
		t.Fatalf("again: %+v %v %q", again, hired, err)
	}
	waitFor(t, "the second request", func() bool { return strings.Contains(rec.screenText(info.Id), "And the tests") })
}
