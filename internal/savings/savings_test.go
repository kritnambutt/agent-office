package savings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/events"
)

func TestTheLogKeepsSavingsAndSumsThem(t *testing.T) {
	log := filepath.Join(t.TempDir(), "sub", File)
	Append(log, Entry{At: 10, Worker: "w-1", By: Squeeze, What: "go test", Raw: 4000, Kept: 400})
	Append(log, Entry{At: 20, Worker: "w-1", By: Squeeze, What: "go test", Raw: 400, Kept: 0})
	Append(log, Entry{At: 30, Worker: "w-2", By: Code, What: "outline", Raw: 800, Kept: 1000})
	os.WriteFile(log+".x", nil, 0o644)
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("not json\n")
	f.Close()
	if got := Read(log, 15, 0); len(got) != 2 || got[0].At != 20 {
		t.Fatalf("since: %+v", got)
	}
	r := Sum(Read(log, 0, 0))
	// 3600 + 400 bytes spared by squeeze; the outline was longer than the file, so it spared none.
	if r.Runs != 3 || r.Saved != 1000 || r.By[0].Key != Squeeze || r.By[0].Runs != 2 || r.By[1].Saved != 0 {
		t.Fatalf("sum %+v", r)
	}
	if r.Commands[0].Key != "go test" || r.Commands[0].By != Squeeze || r.Workers[0].Key != "w-1" {
		t.Fatalf("lines %+v", r)
	}
	m := r.Merge(r)
	if m.Runs != 6 || m.Saved != 2000 || len(m.By) != 2 || m.By[0].Runs != 4 || m.Commands[0].Saved != 2000 {
		t.Fatalf("merge %+v", m)
	}
	if Read(filepath.Join(t.TempDir(), "none"), 0, 0) != nil {
		t.Fatal("no log")
	}
}

func TestALongLogKeepsItsNewerHalf(t *testing.T) {
	log := filepath.Join(t.TempDir(), File)
	what := strings.Repeat("x", 1000)
	n := MaxBytes/1000 + 10
	for i := 1; i <= n; i++ {
		Append(log, Entry{At: int64(i), By: Squeeze, What: what})
	}
	got := Read(log, 0, 0)
	info, _ := os.Stat(log)
	if info.Size() > MaxBytes || len(got) == 0 || got[len(got)-1].At != int64(n) || got[0].At < int64(n/3) {
		t.Fatalf("%d bytes, %d entries from %d", info.Size(), len(got), got[0].At)
	}
}

func TestHeadIsACommandsFirstWords(t *testing.T) {
	for in, want := range map[string]string{
		"git status --short":                "git status",
		"CI=1 FOO=bar pnpm test --silent":   "pnpm test",
		"/usr/bin/go test ./... && echo ok": "go test",
		"ls -la":                            "ls",
		"cargo build 2>&1 | tail":           "cargo build",
		"python3 scripts/x.py":              "python3",
	} {
		if got := Head(in); got != want {
			t.Errorf("Head(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlippedIsTheBigShellOutputNobodyCut(t *testing.T) {
	start := func(call, command string) events.Event {
		args, _ := json.Marshal(map[string]string{"command": command})
		return events.Event{Kind: events.ToolStart, Tool: "Bash", Call: call, Args: args}
	}
	end := func(call string, out int) events.Event {
		return events.Event{Kind: events.ToolEnd, Tool: "Bash", Call: call, Out: out}
	}
	evs := []events.Event{
		start("1", "make check"), end("1", 30000),
		start("2", "make check"), end("2", 10000),
		start("3", "git log"), {Kind: events.Guard, Tool: "Bash", Call: "3", Status: "squeeze"}, end("3", 50000),
		start("4", "ls"), end("4", 300),
		start("5", "agent-office squeeze -- go test"), end("5", 9000),
		{Kind: events.ToolStart, Tool: "Read", Call: "6"}, {Kind: events.ToolEnd, Tool: "Read", Call: "6", Out: 90000},
	}
	got := Slipped(evs)
	if len(got) != 1 || got[0].Command != "make check" || got[0].Runs != 2 || got[0].Out != 40000 || got[0].Tokens != 10000 {
		t.Fatalf("%+v", got)
	}
	joined := JoinSlips(got, []Slip{{Command: "make check", Runs: 1, Out: 2000, Tokens: 500}, {Command: "npm ci", Runs: 1, Out: 99999}})
	if len(joined) != 2 || joined[0].Command != "npm ci" || joined[1].Runs != 3 || joined[1].Tokens != 10500 {
		t.Fatalf("join %+v", joined)
	}
}
