//go:build !windows

package workers

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A DeepSeek Harness worker over ACP, against the fake agent the Node office's tests use: hired,
// prompted, its approval answered from the terminal, kept across a restart and resumed.
func TestADshWorkerOverACP(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node to run the fake agent with")
	}
	fake, _ := filepath.Abs("../../tests/fakes/fake-acp-agent.mjs")
	e := setup(t)
	onPath(t, "dsh", "#!/bin/sh\nexec '"+node+"' '"+fake+"' \"$@\"\n")
	log := filepath.Join(e.data, "invocations.jsonl")
	t.Setenv("DSH_FAKE_LOG", log)
	t.Setenv("DSH_FAKE_SESSIONS", filepath.Join(e.data, "sessions.txt"))
	t.Setenv("DSH_FAKE_ANSWER", filepath.Join(e.data, "answers.jsonl"))

	rec := &recorder{}
	m := e.open(t, rec)
	info, msg := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Prompt: "run the tests", Kind: "agent", Provider: "dsh", Effort: "high"})
	if msg != "" {
		t.Fatal(msg)
	}
	waitFor(t, "the approval", func() bool {
		w, _ := rec.last(info.Id)
		return w.Status == "needs_input" && strings.Contains(rec.screenText(info.Id), "Waiting for approval")
	})
	if w, _ := rec.last(info.Id); deref(w.SessionId) != "sess-1" || w.Action == nil || *w.Action != "test" {
		t.Fatalf("at the approval: %+v", w)
	}
	// Its command line has the profile and the patch that keeps its sessions under the office.
	raw, _ := os.ReadFile(log)
	var inv struct {
		Argv     []string
		Profile  string
		WorkerID string `json:"workerId"`
	}
	_ = json.Unmarshal([]byte(strings.SplitN(string(raw), "\n", 2)[0]), &inv)
	if strings.Join(inv.Argv, " ") != "--profile acp --patch "+filepath.Join(e.data, "dsh-patch.yml") || inv.Profile != "acp" || inv.WorkerID != info.Id {
		t.Fatalf("ran with %+v", inv)
	}

	// The person answers in its terminal: 1 is allow once.
	m.Write(info.Id, "1", "ada")
	m.Write(info.Id, "\r", "ada")
	waitFor(t, "the turn to end", func() bool { w, _ := rec.last(info.Id); return w.Status == "done" })
	w, _ := rec.last(info.Id)
	if w.Usage == nil || deref(w.Usage.ContextSize) != 200000 || w.Usage.Cost != 0.02 || w.Action != nil {
		t.Fatalf("after the turn: %+v %+v", w, w.Usage)
	}
	answers, _ := os.ReadFile(filepath.Join(e.data, "answers.jsonl"))
	if !strings.Contains(string(answers), `"optionId":"allow-once"`) {
		t.Fatalf("answered %s", answers)
	}
	// It has no terminal, but its screen fits the window it's shown in.
	m.Resize(info.Id, 120, 40)
	if w, _ := m.Get(info.Id); w.Cols != 120 || w.Rows != 40 {
		t.Fatalf("resized to %vx%v", w.Cols, w.Rows)
	}
	// A prompt from the office goes over ACP too.
	if err := m.Prompt(info.Id, "again", "ada"); err != "" {
		t.Fatal(err)
	}
	waitFor(t, "the second approval", func() bool { w, _ := rec.last(info.Id); return w.Status == "needs_input" })
	m.Write(info.Id, "\x1b", "ada") // Escape: reject
	waitFor(t, "the second turn to end", func() bool { w, _ := rec.last(info.Id); return w.Status == "done" })

	// A restart: its child can't outlive the office, so it comes back offline, with what it used,
	// and carries on its own session.
	m.Shutdown(true)
	saved, _ := os.ReadFile(filepath.Join(e.data, "workers.json"))
	if !strings.Contains(string(saved), `"usage": {`) || strings.Contains(string(saved), `"pty"`) || !strings.Contains(string(saved), `"sessionId": "sess-1"`) {
		t.Fatalf("workers.json %s", saved)
	}
	rec2 := &recorder{}
	m2 := e.open(t, rec2)
	defer m2.Shutdown(false)
	w, _ = m2.Get(info.Id)
	if w.Usage == nil || deref(w.Usage.ContextSize) != 200000 {
		t.Fatalf("usage not kept: %+v", w.Usage)
	}
	waitFor(t, "it resumed", func() bool {
		w, _ := rec2.last(info.Id)
		return w.Status == "idle" && strings.Contains(rec2.screenText(info.Id), "resumed session sess-1")
	})
	m2.Kill(info.Id)
	if _, ok := m2.Get(info.Id); ok {
		t.Fatal("still there")
	}
}

// A dsh that isn't there: its desk says so, and R can try again.
func TestADshThatWontStart(t *testing.T) {
	e := setup(t)
	onPath(t, "dsh", "#!/bin/sh\necho 'no profile acp' >&2\nexit 3\n")
	rec := &recorder{}
	m := e.open(t, rec)
	defer m.Shutdown(false)
	info, msg := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Provider: "dsh"})
	if msg != "" {
		t.Fatal(msg)
	}
	waitFor(t, "it to exit", func() bool {
		w, _ := rec.last(info.Id)
		return w.Status == "exited" && strings.Contains(rec.screenText(info.Id), "exited with code")
	})
	if text := rec.screenText(info.Id); !strings.Contains(text, "[DeepSeek Harness: no profile acp]") || !strings.Contains(text, "exited with code 3]") {
		t.Fatalf("screen %q", text)
	}
	rec.mu.Lock()
	toasts := strings.Join(rec.toasts, "\n")
	rec.mu.Unlock()
	if !strings.Contains(toasts, "Could not start dsh: no profile acp") {
		t.Fatalf("toasts %q", toasts)
	}
	if err := m.Resume(info.Id, ""); err != "" {
		t.Fatal(err)
	}
}
