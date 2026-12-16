//go:build !windows

package workers

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/pty"
)

// A worker's hooks are taken only on its own provider's route, with its own token, while it runs;
// what they say moves its card.
func TestHooksAreTakenOnlyFromTheirOwnWorker(t *testing.T) {
	e := setup(t)
	onPath(t, "claude", "#!/bin/sh\nprintf 'URL=%s TOKEN=%s.\\r\\n' \"$AGENT_OFFICE_HOOK_URL\" \"$AGENT_OFFICE_HOOK_TOKEN\"\nexec cat >/dev/null\n")
	rec := &recorder{}
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host, HookURL: "http://127.0.0.1:4999"})
	m.Start()
	defer m.Shutdown(false)

	info, msg := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Provider: "claude"})
	if msg != "" {
		t.Fatal(msg)
	}
	env := regexp.MustCompile(`URL=(\S*) TOKEN=(\w*)\.`)
	waitFor(t, "its environment", func() bool { return env.MatchString(rec.screenText(info.Id)) })
	got := env.FindStringSubmatch(rec.screenText(info.Id))
	if got[1] != "http://127.0.0.1:4999" || len(got[2]) != 32 {
		t.Fatalf("its hooks report to %q with %q", got[1], got[2])
	}
	token := got[2]
	start := map[string]any{"session_id": "s1", "source": "startup"}
	for _, c := range []struct{ route, token string }{{"codex", token}, {"nowhere", token}, {"claude", "nope"}, {"claude", ""}} {
		if m.HandleHook(c.route, info.Id, c.token, "SessionStart", start) {
			t.Fatalf("taken on %s with %q", c.route, c.token)
		}
	}
	if m.HandleHook("claude", "w-nobody", token, "SessionStart", start) {
		t.Fatal("taken for a worker that isn't there")
	}
	if w, _ := m.Get(info.Id); w.Status != "starting" || w.SessionId != nil {
		t.Fatalf("moved by a hook it never took: %+v", w)
	}

	if !m.HandleHook("claude", info.Id, token, "SessionStart", start) {
		t.Fatal("its own SessionStart was turned away")
	}
	if w, _ := m.Get(info.Id); w.Status != "idle" || deref(w.SessionId) != "s1" {
		t.Fatalf("after SessionStart: %+v", w)
	}
	m.HandleHook("claude", info.Id, token, "UserPromptSubmit", map[string]any{"session_id": "s1", "prompt": "Fix the login page"})
	m.HandleHook("claude", info.Id, token, "PreToolUse", map[string]any{"session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": "npm test"}})
	w, _ := m.Get(info.Id)
	if w.Status != "working" || deref(w.Activity) != "Bash: npm test" || w.Action == nil || *w.Action != "test" || w.Task == nil || len(w.Feed) != 1 {
		t.Fatalf("at work: %+v", w)
	}
	m.HandleHook("claude", info.Id, token, "PermissionRequest", map[string]any{"session_id": "s1", "tool_name": "Bash"})
	if w, _ := m.Get(info.Id); w.Status != "needs_input" || !strings.HasPrefix(deref(w.Activity), "Wants permission") {
		t.Fatalf("asking: %+v", w)
	}
	m.HandleHook("claude", info.Id, token, "PostToolUse", map[string]any{"session_id": "s1"})
	// The prompt for what was just answered comes late: it's not asking again.
	m.HandleHook("claude", info.Id, token, "Notification", map[string]any{"notification_type": "permission_prompt"})
	if w, _ := m.Get(info.Id); w.Status != "working" {
		t.Fatalf("after the answer: %+v", w)
	}
	m.HandleHook("claude", info.Id, token, "Stop", map[string]any{"session_id": "s1"})
	if w, _ := m.Get(info.Id); w.Status != "done" || w.Action != nil {
		t.Fatalf("after Stop: %+v", w)
	}
	// Its transcript is kept with it, for its usage to be read from.
	m.HandleHook("claude", info.Id, token, "Stop", map[string]any{"session_id": "s1", "transcript_path": "/t/s1.jsonl"})
	saved, _ := os.ReadFile(m.statePath)
	if !strings.Contains(string(saved), `"transcript": "/t/s1.jsonl"`) {
		t.Fatalf("workers.json has no transcript:\n%s", saved)
	}

	// Sent home, it's not there to take any.
	m.Kill(info.Id)
	if m.HandleHook("claude", info.Id, token, "Stop", map[string]any{}) {
		t.Fatal("taken after it was sent home")
	}
	// Only the hooks it took are in its log, in the log's words, and its going home last.
	page, _ := m.Journal().Read(info.Id, 0, 0, 0, 0)
	var kinds []string
	for _, e := range page.Events {
		kinds = append(kinds, string(e.Kind))
	}
	if got := strings.Join(kinds, " "); got != "hire session.start prompt tool.start permission tool.end notify turn.end turn.end home" {
		t.Fatalf("logged %q", got)
	}
}
