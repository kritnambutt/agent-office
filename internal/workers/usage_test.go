//go:build !windows

package workers

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/pty"
)

type fakeLedger struct {
	mu     sync.Mutex
	booked []protocol.Usage
	paused string
}

func (l *fakeLedger) Add(u protocol.Usage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.booked = append(l.booked, u)
}

func (l *fakeLedger) HiringPaused() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.paused
}

func (l *fakeLedger) all() []protocol.Usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]protocol.Usage(nil), l.booked...)
}

func appendLine(t *testing.T, file, line string) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

// A Claude Code worker's usage is read off the transcript its hooks name, a moment after they fire:
// its card shows the total, and the office's ledger is booked only what's new each time.
func TestUsageIsReadOffTheTranscript(t *testing.T) {
	e := setup(t)
	onPath(t, "claude", "#!/bin/sh\nprintf 'TOKEN=%s.\\r\\n' \"$AGENT_OFFICE_HOOK_TOKEN\"\nexec cat >/dev/null\n")
	rec := &recorder{}
	ledger := &fakeLedger{}
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host, HookURL: "http://127.0.0.1:4999", Ledger: ledger})
	m.Start()
	defer m.Shutdown(false)

	info, msg := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Provider: "claude"})
	if msg != "" {
		t.Fatal(msg)
	}
	token := regexp.MustCompile(`TOKEN=(\w+)\.`)
	waitFor(t, "its token", func() bool { return token.MatchString(rec.screenText(info.Id)) })
	tok := token.FindStringSubmatch(rec.screenText(info.Id))[1]

	transcript := filepath.Join(t.TempDir(), "s1.jsonl")
	appendLine(t, transcript, `{"type":"user","message":{"content":"hi"}}`)
	appendLine(t, transcript, `{"type":"assistant","timestamp":"2026-12-16T10:00:00Z","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":1000,"output_tokens":100}}}`)
	m.HandleHook("claude", info.Id, tok, "Stop", map[string]any{"session_id": "s1", "transcript_path": transcript})
	waitFor(t, "its usage", func() bool { w, _ := m.Get(info.Id); return w.Usage != nil && w.Usage.Output == 100 })
	if b := ledger.all(); len(b) != 1 || b[0].Input != 1000 || b[0].Output != 100 || b[0].Calls != 1 || b[0].Cost <= 0 {
		t.Fatalf("booked %+v", b)
	}

	// The same message streamed on, and a new one: only the difference is booked.
	appendLine(t, transcript, `{"type":"assistant","timestamp":"2026-12-16T10:00:01Z","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":1000,"output_tokens":150}}}`)
	appendLine(t, transcript, `{"type":"assistant","timestamp":"2026-12-16T10:00:02Z","message":{"id":"m2","model":"claude-sonnet-4-5","usage":{"input_tokens":200,"output_tokens":20}}}`)
	m.HandleHook("claude", info.Id, tok, "PostToolUse", map[string]any{"session_id": "s1"})
	waitFor(t, "more usage", func() bool { w, _ := m.Get(info.Id); return w.Usage != nil && w.Usage.Output == 170 })
	w, _ := m.Get(info.Id)
	if w.Usage.Input != 1200 || w.Usage.Calls != 2 {
		t.Fatalf("its usage %+v", w.Usage)
	}
	b := ledger.all()
	if len(b) != 2 || b[1].Input != 200 || b[1].Output != 70 || b[1].Calls != 1 {
		t.Fatalf("booked %+v", b)
	}
	// Kept with it: the next office carries on from where this one read to.
	m.persist()
	saved, _ := os.ReadFile(m.statePath)
	if !regexp.MustCompile(`"tracker": \{`).Match(saved) {
		t.Fatalf("workers.json has no tracker:\n%s", saved)
	}

	// Its log has what happened, the spend as differences that add up to its total.
	page, err := m.Journal().Read(info.Id, 0, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	spent := protocol.Usage{}
	for _, e := range page.Events {
		kinds = append(kinds, string(e.Kind))
		if e.Provider != "claude" {
			t.Fatalf("provider %q", e.Provider)
		}
		if e.Usage != nil {
			spent.Input += e.Usage.Input
			spent.Output += e.Usage.Output
			if deref(e.Usage.Model) != "claude-sonnet-4-5" {
				t.Fatalf("usage without its model: %+v", e.Usage)
			}
		}
	}
	if got := strings.Join(kinds, " "); got != "hire turn.end usage tool.end usage" {
		t.Fatalf("logged %q", got)
	}
	if spent.Input != 1200 || spent.Output != 170 {
		t.Fatalf("logged spend %+v", spent)
	}

	// Once the day's budget is spent and hiring pauses, no agent is hired; a shell still is.
	ledger.mu.Lock()
	ledger.paused = "Today's $1.00 budget is spent — no new hires until tomorrow"
	ledger.mu.Unlock()
	if _, msg := m.Spawn(Hire{DeskID: "desk-2", By: "ada", Kind: "agent", Provider: "claude"}); msg != ledger.paused {
		t.Fatalf("hired while paused: %q", msg)
	}
	if _, msg := m.Spawn(Hire{DeskID: "desk-2", By: "ada", Kind: "shell"}); msg != "" {
		t.Fatalf("shell refused: %q", msg)
	}
}

// An agy worker's usage is read off the transcripts its hooks name, its own and its subagents':
// tokens with the cost unknown, kept with it for the next office.
func TestAgyUsageIsReadOffItsTranscripts(t *testing.T) {
	e := setup(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	onPath(t, "agy", "#!/bin/sh\nprintf 'TOKEN=%s.\\r\\n' \"$AGENT_OFFICE_HOOK_TOKEN\"\nexec cat >/dev/null\n")
	rec := &recorder{}
	ledger := &fakeLedger{}
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host, HookURL: "http://127.0.0.1:4999", Ledger: ledger})
	m.Start()
	defer m.Shutdown(false)

	info, msg := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Provider: "antigravity"})
	if msg != "" {
		t.Fatal(msg)
	}
	token := regexp.MustCompile(`TOKEN=(\w+)\.`)
	waitFor(t, "its token", func() bool { return token.MatchString(rec.screenText(info.Id)) })
	tok := token.FindStringSubmatch(rec.screenText(info.Id))[1]

	logs := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "c1", ".system_generated", "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(logs, "transcript.jsonl")
	appendLine(t, transcript, `{"step_index":0,"type":"USER_INPUT","status":"DONE","content":"hi"}`)
	appendLine(t, transcript, `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-high","input_tokens":1000,"cache_read_tokens":0,"output_tokens":100}`)
	// A transcript somewhere else is never read.
	m.HandleHook("antigravity", info.Id, tok, "PostInvocation", map[string]any{"conversationId": "c1", "hookEventName": "PostInvocation", "transcriptPath": "/etc/passwd"})
	m.HandleHook("antigravity", info.Id, tok, "PostInvocation", map[string]any{"conversationId": "c1", "hookEventName": "PostInvocation", "transcriptPath": transcript, "modelName": "gemini-4-neon-high"})
	waitFor(t, "its usage", func() bool { w, _ := m.Get(info.Id); return w.Usage != nil && w.Usage.Output == 100 })
	w, _ := m.Get(info.Id)
	if w.Usage.Input != 1000 || w.Usage.Calls != 1 || w.Usage.CostKnown == nil || *w.Usage.CostKnown || deref(w.Usage.Model) != "gemini-4-neon-high" {
		t.Fatalf("its usage %+v", w.Usage)
	}
	appendLine(t, transcript, `{"step_index":3,"type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-high","input_tokens":200,"cache_read_tokens":900,"output_tokens":20}`)
	m.HandleHook("antigravity", info.Id, tok, "Stop", map[string]any{"conversationId": "c1", "hookEventName": "Stop", "transcriptPath": transcript})
	waitFor(t, "more usage", func() bool { w, _ := m.Get(info.Id); return w.Usage != nil && w.Usage.Output == 120 })
	if b := ledger.all(); len(b) != 2 || b[1].Input != 200 || b[1].CacheRead != 900 || b[1].Calls != 1 {
		t.Fatalf("booked %+v", b)
	}
	page, _ := m.Journal().Read(info.Id, 0, 0, 0, 0)
	var kinds []string
	for _, e := range page.Events {
		kinds = append(kinds, string(e.Kind))
	}
	if got := strings.Join(kinds, " "); got != "hire step.end step.end usage turn.end usage" {
		t.Fatalf("logged %q", got)
	}
	if page.Events[2].Model != "gemini-4-neon-high" {
		t.Fatalf("step without its model: %+v", page.Events[2])
	}

	// The next office has it from workers.json.
	m.persist()
	m2 := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: &recorder{}, Host: host})
	w2, ok := m2.Get(info.Id)
	if !ok || w2.Usage == nil || w2.Usage.Output != 120 || w2.Usage.CacheRead != 900 {
		t.Fatalf("restored %+v", w2.Usage)
	}
}
