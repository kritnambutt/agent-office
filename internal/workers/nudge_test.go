//go:build !windows

package workers

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/pty"
)

// A Claude Code worker that reads or searches three times running is pointed at the code tools, at
// most once every two minutes, and not at all on a floor that has them off; that floor's workers
// start with AGENT_OFFICE_CODE_TOOLS=off.
func TestThreeReadsInARowGetANudgeTowardTheCodeTools(t *testing.T) {
	e := setup(t)
	onPath(t, "claude", "#!/bin/sh\nprintf 'TOKEN=%s CODE=%s.\\r\\n' \"$AGENT_OFFICE_HOOK_TOKEN\" \"$AGENT_OFFICE_CODE_TOOLS\"\nexec cat >/dev/null\n")
	rec := &recorder{}
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	on := true
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host, HookURL: "http://127.0.0.1:4999", CodeTools: func() bool { return on }})
	m.Start()
	defer m.Shutdown(false)
	info, msg := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Provider: "claude"})
	if msg != "" {
		t.Fatal(msg)
	}
	token := regexp.MustCompile(`TOKEN=(\w+) CODE=(\w*)\.`)
	waitFor(t, "its token", func() bool { return token.MatchString(rec.screenText(info.Id)) })
	got := token.FindStringSubmatch(rec.screenText(info.Id))
	tok := got[1]
	if got[2] != "" {
		t.Fatalf("AGENT_OFFICE_CODE_TOOLS=%s with the tools on", got[2])
	}
	ran := func(tool string) string {
		_, answer := m.Hook("claude", info.Id, tok, "PostToolUse", map[string]any{"session_id": "s1", "tool_name": tool})
		return answer
	}
	for i, tool := range []string{"Read", "Grep", "Bash", "Read", "Read"} {
		if a := ran(tool); a != "{}" {
			t.Fatalf("call %d (%s) nudged: %s", i, tool, a)
		}
	}
	if a := ran("Grep"); !strings.Contains(a, `"hookEventName":"PostToolUse"`) || !strings.Contains(a, "office-code") {
		t.Fatalf("the third in a row: %s", a)
	}
	for range 4 {
		if a := ran("Read"); a != "{}" {
			t.Fatalf("nudged again within two minutes: %s", a)
		}
	}
	m.mu.Lock()
	m.workers[info.Id].reading.nudged = time.Now().Add(-3 * time.Minute)
	m.mu.Unlock()
	on = false
	for range 3 {
		if a := ran("Read"); a != "{}" {
			t.Fatalf("nudged with the code tools off: %s", a)
		}
	}
	on = true
	if a := ran("Read"); a == "{}" {
		t.Fatal("no nudge once the tools are back on and two minutes have gone")
	}
	page, _ := m.Journal().Read(info.Id, 0, 0, 0, 0)
	n := 0
	for _, ev := range page.Events {
		if ev.Status == "nudge" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d nudges logged", n)
	}
}
