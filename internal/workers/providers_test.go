//go:build !windows

package workers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/pty"
)

// argsAgent prints the command line it got, one word a line, and waits.
const argsAgent = `#!/bin/sh
printf 'ARGS'
for a in "$@"; do printf '|%s' "$a"; done
printf '\r\n'
exec cat
`

func onPath(t *testing.T, name, script string) {
	t.Helper()
	bin := strings.SplitN(os.Getenv("PATH"), ":", 2)[0]
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestEachProviderStartsWithItsOwnCommandLine(t *testing.T) {
	e := setup(t)
	onPath(t, "codex", argsAgent)
	onPath(t, "cursor-agent", argsAgent)
	rec := &recorder{}
	m := e.open(t, rec)
	defer m.Shutdown(false)

	model := "gpt-5.5"
	bad := "gpt 5"
	// A model or effort the provider doesn't take is turned down before anything else.
	if _, err := m.Spawn(Hire{DeskID: "nowhere", Kind: "agent", Provider: "codex", Model: &bad}); err != "Invalid Codex model" && !strings.Contains(err, "model") {
		t.Fatalf("bad model: %q", err)
	}
	if _, err := m.Spawn(Hire{DeskID: "desk-1", Kind: "agent", Provider: "cursor", Effort: "high"}); !strings.Contains(err, "Reasoning effort can only be selected for") {
		t.Fatalf("cursor effort: %q", err)
	}
	info, err := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Prompt: "- fix login", Kind: "agent", Provider: "codex", Model: &model, Effort: "high"})
	if err != "" {
		t.Fatal(err)
	}
	if deref(info.Model) != model || deref(info.Effort) != "high" {
		t.Fatalf("hired %+v", info)
	}
	waitFor(t, "codex's command line", func() bool { return strings.Contains(rec.screenText(info.Id), "ARGS|") })
	line := rec.screenText(info.Id)
	for _, want := range []string{"|--model|gpt-5.5|-c|model_reasoning_effort=\"high\"|-c|hooks.SessionStart=", "hook' 'codex' 'SessionStart'", "|--no-alt-screen|--|- fix login"} {
		if !strings.Contains(strings.ReplaceAll(line, "\n", ""), want) {
			t.Fatalf("codex ran %q, missing %q", line, want)
		}
	}
	// It reports with hooks of its own, so it's starting until they say otherwise.
	if w, _ := rec.last(info.Id); w.Status != "starting" {
		t.Fatalf("codex status %s", w.Status)
	}

	// Cursor's hooks go in the folder it works in for as long as it runs there.
	cur, err := m.Spawn(Hire{DeskID: "desk-2", By: "ada", Kind: "agent", Provider: "cursor"})
	if err != "" {
		t.Fatal(err)
	}
	hooks := filepath.Join(e.dir, ".cursor", "hooks.json")
	waitFor(t, "cursor's command line", func() bool { return strings.Contains(rec.screenText(cur.Id), "ARGS|--trust") })
	if data, err := os.ReadFile(hooks); err != nil || !strings.Contains(string(data), "'hook' 'cursor' 'stop' '"+cur.Id+"'") {
		t.Fatalf("hooks.json %s %v", data, err)
	}
	m.Kill(cur.Id)
	if _, err := os.Stat(hooks); !os.IsNotExist(err) {
		t.Fatalf("hooks.json left behind: %v", err)
	}
}

// notLoggedIn is a claude that isn't signed in on this machine.
const notLoggedIn = `#!/bin/sh
printf 'Welcome\r\nNot logged in · Run /login\r\n> '
read line
printf '\033[2J\033[HSigned in\r\n> '
exec cat
`

func TestAScreenThatSaysItCantBeUsedNeedsAHuman(t *testing.T) {
	e := setup(t)
	onPath(t, "claude", notLoggedIn)
	rec := &recorder{}
	m := e.open(t, rec)
	defer m.Shutdown(false)
	info, err := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent"})
	if err != "" {
		t.Fatal(err)
	}
	waitFor(t, "it flagged", func() bool {
		w, _ := rec.last(info.Id)
		return w.Status == "needs_input" && strings.Contains(deref(w.Activity), "isn't signed in")
	})
	// Signed in now: the screen moves on, and so does it.
	m.Write(info.Id, "/login\r", "ada")
	waitFor(t, "it cleared", func() bool { w, _ := rec.last(info.Id); return w.Status == "idle" && w.Activity == nil })
}

func TestAnAgentOtherThanClaudeHasTheShimsFirstOnItsPath(t *testing.T) {
	e := setup(t)
	onPath(t, "codex", "#!/bin/sh\nprintf 'FIRST|%s|STORE|%s\\r\\n' \"${PATH%%:*}\" \"$AGENT_OFFICE_SQUEEZE_STORE\"\nexec cat\n")
	rec := &recorder{}
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host, HookURL: "http://127.0.0.1:4999"})
	m.Start()
	defer m.Shutdown(false)
	if m.shims == "" {
		t.Fatal("no shims")
	}
	info, err := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Provider: "codex"})
	if err != "" {
		t.Fatal(err)
	}
	waitFor(t, "its PATH", func() bool { return strings.Contains(rec.screenText(info.Id), "STORE|") })
	line := strings.ReplaceAll(rec.screenText(info.Id), "\n", "")
	if !strings.Contains(line, "FIRST|"+m.shims+"|") || !strings.Contains(line, "STORE|"+filepath.Join(e.data, "squeeze")) {
		t.Fatalf("codex started with %q", line)
	}
}
