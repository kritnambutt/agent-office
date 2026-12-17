//go:build !windows

package workers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/hive-deck/internal/events"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/pty"
)

// TestHelperHost is the terminal host when a test starts one as its own process (Client.Exe).
func TestHelperHost(t *testing.T) {
	if os.Getenv("WORKERS_TEST_HOST") != "1" {
		t.Skip("run by the other tests")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	os.Exit(pty.RunHost(args))
}

// fakeAgent is a `claude` on PATH: `claude -p` names tasks, anything else says it's ready and
// echoes what it's typed, as the contract tests' fake does.
const fakeAgent = `#!/bin/sh
if [ "$1" = "-p" ]; then
  cat >/dev/null
  printf '%s\n' '{"structured_output":{"name":"Greeter","summary":"Saying hello"}}'
  exit 0
fi
printf 'fake agent ready\r\n> '
exec cat
`

type recorder struct {
	mu      sync.Mutex
	updates []protocol.WorkerInfo
	removed []string
	data    []string
	screens map[string]map[string][]protocol.Run // every row as the diffs leave it
	rows    map[string]int
	toasts  []string
}

func (r *recorder) Update(info protocol.WorkerInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, info)
}
func (r *recorder) Remove(id string, _ protocol.WorkerInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removed = append(r.removed, id)
}
func (r *recorder) Data(_ string, data string, _ []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data = append(r.data, data)
}
func (r *recorder) Screen(id string, f *pty.Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.screens == nil {
		r.screens, r.rows = map[string]map[string][]protocol.Run{}, map[string]int{}
	}
	if f.Full || r.screens[id] == nil {
		r.screens[id] = map[string][]protocol.Run{}
	}
	for k, v := range f.Lines {
		r.screens[id][k] = v
	}
	r.rows[id] = f.Rows
}
func (r *recorder) Toast(text, _ string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toasts = append(r.toasts, text)
}

func (r *recorder) last(id string) (protocol.WorkerInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.updates) - 1; i >= 0; i-- {
		if r.updates[i].Id == id {
			return r.updates[i], true
		}
	}
	return protocol.WorkerInfo{}, false
}

func (r *recorder) screenText(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	lines := r.screens[id]
	var b strings.Builder
	for i := range r.rows[id] {
		for _, run := range lines[itoa(i)] {
			b.WriteString(run.V0)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type env struct {
	dir, data string
}

func setup(t *testing.T) env {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	e := env{dir: filepath.Join(root, "project"), data: filepath.Join(root, "project", ".agent-office")}
	for _, d := range []string{bin, e.data} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeAgent), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("WORKERS_TEST_HOST", "1")
	// The host clears its socket as it goes: let it, before the folder is removed.
	t.Cleanup(func() {
		for range 100 {
			if _, err := os.Stat(filepath.Join(e.data, "pty.sock")); err != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	return e
}

func (e env) open(t *testing.T, rec *recorder) *Manager {
	t.Helper()
	host := pty.NewClient(e.data, nil)
	host.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec, Host: host})
	m.Start()
	return m
}

func TestHireTypeAndSendHome(t *testing.T) {
	e := setup(t)
	rec := &recorder{}
	m := e.open(t, rec)
	defer m.Shutdown(false)

	if _, err := m.Spawn(Hire{DeskID: "nowhere", By: "ada", Prompt: "", Kind: "agent"}); err != "Unknown desk" {
		t.Fatalf("unknown desk: %q", err)
	}
	if _, err := m.Spawn(Hire{DeskID: "desk-17", By: "ada", Prompt: "", Kind: "agent"}); !strings.Contains(err, "isn't built yet") {
		t.Fatalf("wing desk: %q", err)
	}
	info, err := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Prompt: "say hi", Kind: "agent"})
	if err != "" {
		t.Fatal(err)
	}
	if info.Status != "starting" || info.Name != "Pixel" || deref(info.Prompt) != "say hi" || info.Task == nil {
		t.Fatalf("hired %+v", info)
	}
	if _, err := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Prompt: "", Kind: "shell"}); err != "That desk is taken" {
		t.Fatalf("taken desk: %q", err)
	}
	path := os.Getenv("PATH")
	os.Setenv("PATH", filepath.Dir(m.agentPath)) // only the fake claude
	if _, err := m.Spawn(Hire{DeskID: "desk-2", By: "ada", Prompt: "", Kind: "agent", Provider: "codex"}); err != "Codex isn't installed on this machine: install it, or hire with another CLI" {
		t.Fatalf("codex not installed: %q", err)
	}
	os.Setenv("PATH", path)
	id := info.Id
	waitFor(t, "its screen", func() bool { return strings.Contains(rec.screenText(id), "fake agent ready\n>") })
	waitFor(t, "its task named", func() bool {
		w, _ := rec.last(id)
		return w.Task != nil && w.Task.Name == "Greeter"
	})

	data, cols, rows, ok := m.Attach(id, "c1", "ada")
	if !ok || cols != 100 || rows != 30 || !strings.Contains(data, "fake agent ready") {
		t.Fatalf("attach %q %d %d %v", data, cols, rows, ok)
	}
	waitFor(t, "ada viewing", func() bool { w, _ := rec.last(id); return len(w.ViewerIds) == 1 && w.Viewers[0] == "ada" })
	m.Write(id, "hi\r", "ada")
	waitFor(t, "the echo", func() bool { return strings.Contains(rec.screenText(id), "> hi") })
	waitFor(t, "data for the viewer", func() bool {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return strings.Contains(strings.Join(rec.data, ""), "hi")
	})
	waitFor(t, "ada's input", func() bool { w, _ := rec.last(id); return w.LastInput != nil && w.LastInput.By == "ada" })
	m.Detach(id, "c1")
	waitFor(t, "nobody viewing", func() bool { w, _ := rec.last(id); return len(w.ViewerIds) == 0 })

	m.Kill(id)
	waitFor(t, "it gone", func() bool {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return len(rec.removed) == 1 && rec.removed[0] == id
	})
	if len(m.List()) != 0 {
		t.Fatal("still listed")
	}
}

type terminalWithBufferedOutput struct{ pty.Proc }

func (terminalWithBufferedOutput) OnData(receive func(string)) { receive("ready") }
func (terminalWithBufferedOutput) OnExit(func(pty.Exit))       {}
func (terminalWithBufferedOutput) Subscribe(func(string), func(pty.Exit)) ([]string, *pty.Exit) {
	return []string{"ready"}, nil
}

func TestFollowReplaysBufferedTerminalOutput(t *testing.T) {
	m := &Manager{}
	screen := pty.NewScreen(20, 5)
	defer screen.Close()
	w := &worker{screen: screen}
	followed := make(chan struct{})
	go func() {
		m.mu.Lock()
		m.follow(w, terminalWithBufferedOutput{}, "")
		m.mu.Unlock()
		close(followed)
	}()

	select {
	case <-followed:
	case <-time.After(time.Second):
		t.Fatal("following a terminal with buffered output blocked")
	}
	if got := screen.Snapshot(); !strings.Contains(got, "ready") {
		t.Fatalf("buffered output did not reach the screen: %q", got)
	}
}

func TestShutdownIgnoresLocalTerminalExit(t *testing.T) {
	e := setup(t)
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude"})
	shutdown := sync.OnceFunc(func() { m.Shutdown(false) })
	t.Cleanup(shutdown)

	info, err := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent"})
	if err != "" {
		t.Fatal(err)
	}
	m.mu.Lock()
	proc := m.workers[info.Id].proc
	m.mu.Unlock()
	if proc == nil {
		t.Fatal("worker terminal did not start")
	}
	exited := make(chan struct{})
	proc.OnExit(func(pty.Exit) { close(exited) })

	shutdown()
	// Terminal callbacks run in registration order, so the manager has handled the exit by now.
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("worker terminal did not exit")
	}
	for _, event := range m.Journal().Tail(info.Id, 10) {
		if event.Kind == events.Exit {
			t.Fatal("terminal killed by shutdown wrote an exit event")
		}
	}
}

func TestShellExits(t *testing.T) {
	e := setup(t)
	rec := &recorder{}
	m := e.open(t, rec)
	defer m.Shutdown(false)
	info, err := m.Spawn(Hire{DeskID: "beanbag-1", By: "ada", Prompt: "", Kind: "shell"})
	if err != "" {
		t.Fatal(err)
	}
	if info.Provider != nil || !strings.HasSuffix(info.Name, " 🐚") {
		t.Fatalf("shell %+v", info)
	}
	waitFor(t, "idle", func() bool { w, _ := rec.last(info.Id); return w.Status == "idle" })
	m.Write(info.Id, "exit 3\r", "ada")
	waitFor(t, "exited", func() bool { w, _ := rec.last(info.Id); return w.Status == "exited" })
	if w, _ := rec.last(info.Id); deref(w.ExitCode) != 3 {
		t.Fatalf("exit code %v", w.ExitCode)
	}
	waitFor(t, "the exit line", func() bool {
		return strings.Contains(rec.screenText(info.Id), "exited with code 3 — press R to restart")
	})
	if err := m.Resume(info.Id, ""); err != "" {
		t.Fatal(err)
	}
	waitFor(t, "idle again", func() bool { w, _ := rec.last(info.Id); return w.Status == "idle" })
}

func TestRestartAdoptsTerminals(t *testing.T) {
	e := setup(t)
	rec := &recorder{}
	m := e.open(t, rec)
	info, _ := m.Spawn(Hire{DeskID: "desk-2", By: "ada", Prompt: "say hi", Kind: "agent"})
	waitFor(t, "its screen", func() bool { return strings.Contains(rec.screenText(info.Id), "fake agent ready") })
	m.Write(info.Id, "before\r", "ada")
	waitFor(t, "the echo", func() bool { return strings.Contains(rec.screenText(info.Id), "before") })
	m.Shutdown(true) // a restart: the terminal stays up in the host

	var saved []map[string]any
	raw, _ := os.ReadFile(filepath.Join(e.data, "workers.json"))
	if err := json.Unmarshal(raw, &saved); err != nil || len(saved) != 1 {
		t.Fatalf("workers.json %s %v", raw, err)
	}
	if p, _ := saved[0]["pty"].(map[string]any); p == nil || p["id"] == "" {
		t.Fatalf("no terminal claim: %s", raw)
	}

	rec2 := &recorder{}
	m2 := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Events: rec2, Host: func() *pty.Client {
		c := pty.NewClient(e.data, nil)
		c.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
		return c
	}()})
	defer m2.Shutdown(false)
	if ws := m2.List(); len(ws) != 1 || ws[0].Status != "offline" || ws[0].Task == nil {
		t.Fatalf("restored %+v", ws)
	}
	m2.Start()
	w, _ := m2.Get(info.Id)
	if w.Status == "offline" || w.Status == "exited" {
		t.Fatalf("not adopted: %s", w.Status)
	}
	data, _, _, _ := m2.Attach(info.Id, "c2", "bo")
	if !strings.Contains(data, "before") {
		t.Fatalf("lost the screen: %q", data)
	}
	m2.Write(info.Id, "after\r", "bo")
	waitFor(t, "the same program", func() bool { return strings.Contains(rec2.screenText(info.Id), "after") })
}

func TestPersistKeepsWhatItDoesNotUse(t *testing.T) {
	e := setup(t)
	saved := `[{"id":"w1","owner":"bo","kind":"agent","provider":"codex","deskId":"desk-3","name":"Nova","color":"#fff",
"createdBy":"bo","createdAt":5,"prompt":"fix   the\nbug","tracker":{"transcript":"/x.jsonl","cost":2},"codexSession":"abc",
"hookToken":"tok","pty":{"id":"p9","status":"weird","acked":false},"midTurn":true},
{"id":"w2","kind":"shell","deskId":"desk-3","name":"Dup"},{"id":"w3","deskId":"desk-99"}]`
	if err := os.WriteFile(filepath.Join(e.data, "workers.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Host: pty.NewClient(e.data, nil)})
	defer m.Shutdown(false)
	m.mu.Lock()
	w := m.workers["w1"]
	if len(m.workers) != 1 || w == nil || w.saved == nil || w.saved.ID != "p9" || w.saved.Status != "idle" || w.saved.Acked || !w.interrupted || w.hookToken != "tok" || w.prompts[0] != "fix the bug" {
		m.mu.Unlock()
		t.Fatalf("restored %+v", w)
	}
	m.persist()
	m.mu.Unlock()
	raw, _ := os.ReadFile(filepath.Join(e.data, "workers.json"))
	var again []map[string]any
	if err := json.Unmarshal(raw, &again); err != nil || len(again) != 1 {
		t.Fatalf("saved %s", raw)
	}
	got := again[0]
	if got["owner"] != "bo" || got["codexSession"] != "abc" || got["tracker"].(map[string]any)["cost"] != 2.0 || got["provider"] != "codex" || got["midTurn"] != true || got["pty"] != nil {
		t.Fatalf("saved %s", raw)
	}
	if !strings.HasPrefix(string(raw), "[\n  {\n    \"id\": \"w1\",\n    \"owner\": \"bo\",") {
		t.Fatalf("layout %s", raw)
	}
}

func TestFeedComesBackFromTheLog(t *testing.T) {
	e := setup(t)
	saved := `[{"id":"w1","kind":"agent","provider":"claude","deskId":"desk-3","name":"Nova"}]`
	if err := os.WriteFile(filepath.Join(e.data, "workers.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	log := events.Open(filepath.Join(e.data, "events"))
	no := false
	for _, ev := range []events.Event{
		{Kind: events.Hire, At: 1},
		{Kind: events.ToolStart, At: 2, Tool: "Bash", Args: json.RawMessage(`{"command":"go test ./..."}`)},
		{Kind: events.ToolEnd, At: 3, Tool: "Bash", Args: json.RawMessage(`{"command":"go test ./..."}`), OK: &no},
		{Kind: events.SubagentStart, At: 4, Agent: "a1", AgentType: "Explore"},
		{Kind: events.SubagentStop, At: 5, Agent: "a1", AgentType: "Explore"},
	} {
		ev.Worker = "w1"
		log.Append(ev)
	}
	m := New(Options{Dir: e.dir, DataDir: e.data, AgentCmd: "claude", Host: pty.NewClient(e.data, nil)})
	defer m.Shutdown(false)
	m.mu.Lock()
	defer m.mu.Unlock()
	var got []string
	for _, f := range m.workers["w1"].info.Feed {
		got = append(got, f.Kind+" "+f.Text)
	}
	want := []string{"tool Bash: go test ./...", "tool Bash: go test ./... ✗", "agent ▶ Explore", "agent ■ Explore done"}
	if !slices.Equal(got, want) {
		t.Fatalf("feed %q", got)
	}
}
