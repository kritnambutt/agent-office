//go:build !windows

package workers

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/guard"
	"github.com/kritnambutt/agent-office/internal/pty"
)

// A tool call a worker's hook names is checked against the guard's rules: the hook's answer is the
// decision in its CLI's terms, and the log has what was decided.
func TestToolCallsAreCheckedAgainstTheGuard(t *testing.T) {
	e := setup(t)
	rules := filepath.Join(e.data, guard.FileName)
	if err := os.WriteFile(rules, []byte(`{"rules":[{"tool":"Bash","match":"rm -rf /$","action":"deny","reason":"No"},{"tool":"Bash","match":"^npm ","replace":"pnpm ","action":"allow"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	onPath(t, "claude", "#!/bin/sh\nprintf 'TOKEN=%s.\\r\\n' \"$AGENT_OFFICE_HOOK_TOKEN\"\nexec cat >/dev/null\n")
	rec := &recorder{}
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host, HookURL: "http://127.0.0.1:4999", Guard: guard.Open(rules)})
	m.Start()
	defer m.Shutdown(false)
	info, msg := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Provider: "claude"})
	if msg != "" {
		t.Fatal(msg)
	}
	token := regexp.MustCompile(`TOKEN=(\w+)\.`)
	waitFor(t, "its token", func() bool { return token.MatchString(rec.screenText(info.Id)) })
	tok := token.FindStringSubmatch(rec.screenText(info.Id))[1]

	call := func(command string) string {
		taken, answer := m.Hook("claude", info.Id, tok, "PreToolUse", map[string]any{"session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": command}})
		if !taken {
			t.Fatal("not taken")
		}
		return answer
	}
	if got := call("rm -rf /"); got != `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"No"}}` {
		t.Fatalf("deny: %s", got)
	}
	if got := call("npm test"); got != `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"pnpm test"}}}` {
		t.Fatalf("rewrite: %s", got)
	}
	if got := call("ls"); got != "{}" {
		t.Fatalf("no rule: %s", got)
	}
	// Another worker's token decides nothing.
	if taken, answer := m.Hook("claude", info.Id, "nope", "PreToolUse", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "rm -rf /"}}); taken || answer != "{}" {
		t.Fatalf("taken with a wrong token: %v %s", taken, answer)
	}

	page, _ := m.Journal().Read(info.Id, 0, 0, 0, 0)
	var got []string
	for _, ev := range page.Events {
		got = append(got, string(ev.Kind)+":"+ev.Status+":"+string(ev.Args))
	}
	want := `hire:agent:|tool.start::{"command":"rm -rf /"}|guard:deny:|tool.start::{"command":"npm test"}|guard:allow:{"command":"pnpm test"}|tool.start::{"command":"ls"}`
	if strings.Join(got, "|") != want {
		t.Fatalf("logged\n%s\nwant\n%s", strings.Join(got, "|"), want)
	}
	if page.Events[2].Rule != rules+"#1" || page.Events[2].Text != "No" || !*page.Events[2].OK {
		t.Fatalf("guard event %+v", page.Events[2])
	}

	// A plain command a filter is for goes through squeeze, and is asked about as it would have been.
	if got := call("go test ./..."); got != `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"squeeze go test ./..."}}}` {
		t.Fatalf("squeeze: %s", got)
	}
	if _, got := m.Hook("claude", info.Id, tok, "PreToolUse", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./...", "run_in_background": true}}); got != "{}" {
		t.Fatalf("in the background: %s", got)
	}
	if got := call("go test ./... | tail"); got != "{}" {
		t.Fatalf("piped: %s", got)
	}
	page, _ = m.Journal().Read(info.Id, 0, 0, 0, 0)
	last := page.Events[len(page.Events)-3]
	if last.Kind != "guard" || last.Status != "squeeze" || last.Rule != "squeeze" || string(last.Args) != `{"command":"squeeze go test ./..."}` {
		t.Fatalf("squeeze event %+v", last)
	}
}
