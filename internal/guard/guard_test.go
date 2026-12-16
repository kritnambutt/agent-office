package guard

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRulesDecideTheFirstMatch(t *testing.T) {
	dir := t.TempDir()
	floor, office := filepath.Join(dir, "floor.json"), filepath.Join(dir, "office.json")
	write(t, floor, `{"rules": [
		{"tool": "Bash|run_command|shell", "match": "\\brm -rf /(\\s|$)", "action": "deny", "reason": "Not on this machine"},
		{"tool": "Bash", "match": "^npm ", "replace": "pnpm ", "action": "allow"},
		{"providers": ["codex"], "tool": "apply_patch", "action": "ask"},
		{"tool": "Write", "field": "file_path", "match": "\\.env$", "action": "ask", "reason": "Secrets file"},
		{"tool": "Bash", "match": "^git push", "set": {"command": "git push --dry-run"}, "action": "ask"}
	]}`)
	write(t, office, `{"rules": [{"tool": "WebFetch", "action": "deny"}, {"action": "allow", "tool": "Bash"}]}`)
	g := Open(floor, filepath.Join(dir, "missing.json"), office)

	cases := []struct {
		call Call
		want *Decision
	}{
		{Call{Provider: "claude", Tool: "Bash", Args: map[string]any{"command": "rm -rf / "}}, &Decision{Action: "deny", Reason: "Not on this machine", Rule: floor + "#1"}},
		{Call{Provider: "antigravity", Tool: "run_command", Args: map[string]any{"CommandLine": "sudo rm -rf /"}}, &Decision{Action: "deny", Reason: "Not on this machine", Rule: floor + "#1"}},
		{Call{Provider: "claude", Tool: "Bash", Args: map[string]any{"command": "rm -rf /tmp/x"}}, &Decision{Action: "allow", Rule: office + "#2"}},
		{Call{Provider: "claude", Tool: "Bash", Args: map[string]any{"command": "npm test", "timeout": 5.0}},
			&Decision{Action: "allow", Args: map[string]any{"command": "pnpm test", "timeout": 5.0}, Changed: []string{"command"}, Rule: floor + "#2"}},
		{Call{Provider: "claude", Tool: "apply_patch"}, nil},
		{Call{Provider: "codex", Tool: "apply_patch"}, &Decision{Action: "ask", Rule: floor + "#3"}},
		{Call{Provider: "claude", Tool: "Write", Args: map[string]any{"file_path": "/a/.env", "content": "x"}}, &Decision{Action: "ask", Reason: "Secrets file", Rule: floor + "#4"}},
		{Call{Provider: "claude", Tool: "Write", Args: map[string]any{"file_path": "/a/b.go"}}, nil},
		{Call{Provider: "claude", Tool: "Bash", Args: map[string]any{"command": "git push origin main"}},
			&Decision{Action: "ask", Args: map[string]any{"command": "git push --dry-run"}, Changed: []string{"command"}, Rule: floor + "#5"}},
		{Call{Provider: "claude", Tool: "WebFetch", Args: map[string]any{"url": "https://x.dev"}}, &Decision{Action: "deny", Rule: office + "#1"}},
		// "Bash" is the whole name, not part of one.
		{Call{Provider: "claude", Tool: "BashOutput"}, nil},
		// A command that may have been cut short on its way is decided, but not rewritten.
		{Call{Provider: "claude", Tool: "Bash", Args: map[string]any{"command": "npm " + strings.Repeat("x", 1996)}, CutAt: 2000}, &Decision{Action: "allow", Rule: floor + "#2"}},
	}
	for _, c := range cases {
		if got := g.Decide(c.call); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %v:\n got %+v\nwant %+v", c.call.Tool, c.call.Args, got, c.want)
		}
	}
	if errs := g.Errors(); len(errs) != 0 {
		t.Fatalf("errors %v", errs)
	}

	// A file with a bad rule decides nothing, and says why; mended, it's read again.
	write(t, floor, `{"rules": [{"tool": "Bash", "action": "maybe"}]}`)
	later := time.Now().Add(time.Second)
	_ = os.Chtimes(floor, later, later)
	if d := g.Decide(Call{Tool: "Bash", Args: map[string]any{"command": "rm -rf /"}}); d == nil || d.Rule != office+"#2" {
		t.Fatalf("with a bad floor file: %+v", d)
	}
	if err := g.Errors()[floor]; err == nil || !strings.Contains(err.Error(), `rule 1: action "maybe"`) {
		t.Fatalf("error %v", err)
	}
	for _, bad := range []string{`{"rules":[{"action":"deny","set":{"a":1}}]}`, `{"rules":[{"action":"ask","replace":"x"}]}`, `{"rules":[{"action":"ask","match":"("}]}`, `nope`} {
		write(t, floor, bad)
		later = later.Add(time.Second)
		_ = os.Chtimes(floor, later, later)
		if g.Errors()[floor] == nil {
			t.Errorf("%s taken", bad)
		}
	}
	// No rules at all: nothing is decided.
	if d := Open(filepath.Join(dir, "none.json")).Decide(Call{Tool: "Bash"}); d != nil {
		t.Fatalf("no rules decided %+v", d)
	}
	var none *Rules
	if none.Decide(Call{Tool: "Bash"}) != nil {
		t.Fatal("nil rules decided")
	}
}

func TestEachCLIHearsTheDecisionItsOwnWay(t *testing.T) {
	deny := &Decision{Action: "deny"}
	rewrite := &Decision{Action: "allow", Reason: "pnpm here", Args: map[string]any{"command": "pnpm test", "timeout": 5.0}, Changed: []string{"command"}}
	ask := &Decision{Action: "ask", Reason: "Check first"}
	for _, c := range []struct {
		provider string
		d        *Decision
		want     string
		ok       bool
	}{
		{"claude", deny, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Refused by the office's guard rules"}}`, true},
		{"claude", rewrite, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"pnpm here","updatedInput":{"command":"pnpm test","timeout":5}}}`, true},
		{"claude", ask, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"Check first"}}`, true},
		{"codex", deny, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Refused by the office's guard rules"}}`, true},
		{"codex", rewrite, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"pnpm test","timeout":5}}}`, true},
		{"codex", ask, `{}`, false},
		{"codex", &Decision{Action: "allow"}, `{}`, false},
		{"antigravity", deny, `{"decision":"deny"}`, true},
		{"antigravity", rewrite, `{"decision":"auto_approve","overwrite":{"command":"pnpm test"},"reason":"pnpm here"}`, true},
		{"antigravity", ask, `{"decision":"force_ask","reason":"Check first"}`, true},
		{"cursor", deny, `{}`, false},
		{"claude", nil, `{}`, false},
		// Arguments changed with no decision of the rules (squeeze): only Claude Code takes that.
		{"claude", &Decision{Args: map[string]any{"command": "squeeze make"}}, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"squeeze make"}}}`, true},
		{"codex", &Decision{Args: map[string]any{"command": "squeeze make"}}, `{}`, false},
		{"antigravity", &Decision{Args: map[string]any{"command": "squeeze make"}}, `{}`, false},
		{"claude", &Decision{}, `{}`, false},
	} {
		got, ok := Answer(c.provider, c.d)
		if got != c.want || ok != c.ok {
			t.Errorf("%s %+v: %s %v, want %s %v", c.provider, c.d, got, ok, c.want, c.ok)
		}
	}
}
