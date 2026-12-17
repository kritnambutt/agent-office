package meetings

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// fakeWorkers is a table of agents that do what they're told at once: each prompt that names a
// file to write gets it written.
type fakeWorkers struct {
	mu      sync.Mutex
	workers []protocol.WorkerInfo
	told    map[string][]string
}

func (f *fakeWorkers) DefaultProvider() string { return "claude" }
func (f *fakeWorkers) OfficeDefault() protocol.AgentChoice {
	return protocol.AgentChoice{Provider: "claude"}
}
func (f *fakeWorkers) List() []protocol.WorkerInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.WorkerInfo{}, f.workers...)
}
func (f *fakeWorkers) Seat(deskID, by, prompt, provider string, model *string, effort protocol.AgentEffort, meeting string, wt *protocol.MeetingWorktree, owner string) (protocol.WorkerInfo, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := protocol.WorkerInfo{Id: "w" + deskID, Name: "N" + deskID, DeskId: deskID, Status: "idle", Meeting: &meeting}
	f.workers = append(f.workers, w)
	f.told[w.Id] = append(f.told[w.Id], prompt)
	return w, ""
}
func (f *fakeWorkers) Prompt(id, text, by string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.told[id] = append(f.told[id], text)
	return ""
}
func (f *fakeWorkers) Write(id, data, by string) {}
func (f *fakeWorkers) Kill(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, w := range f.workers {
		if w.Id == id {
			f.workers = append(f.workers[:i], f.workers[i+1:]...)
			return
		}
	}
}

func TestDebateRunsToTheDecision(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, ".agent-office")
	os.MkdirAll(data, 0o700)
	fw := &fakeWorkers{told: map[string][]string{}}
	var states []protocol.MeetingState
	var mu sync.Mutex
	r := Open(dir, data, fw, nil, Events{
		Update: func(s protocol.MeetingState) { mu.Lock(); states = append(states, s); mu.Unlock() },
		Prompt: func(id string) string { return id + " {{file}}{{output}}" },
	})
	defer r.Shutdown()
	if err := r.Start(Request{Pattern: "debate", Prompt: "Pick a cache", Rounds: 2, Roles: []string{"Chair", "Skeptic"}}, "ada", ""); err != "" {
		t.Fatal(err)
	}
	if got := r.State().Current.Output; got != "docs/decisions/pick-a-cache.md" {
		t.Fatalf("output %q", got)
	}
	// Each worker writes the file its last prompt names, and ends its turn.
	work := func() {
		st := r.State().Current
		for _, turn := range st.Turns {
			p := filepath.Join(dir, turn.File)
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte("notes\n"), 0o644)
		}
		fw.mu.Lock()
		for i := range fw.workers {
			fw.workers[i].Status = "working"
		}
		fw.mu.Unlock()
		r.pump()
		fw.mu.Lock()
		for i := range fw.workers {
			fw.workers[i].Status = "done"
		}
		fw.mu.Unlock()
		r.pump()
	}
	work() // round 1: proposals
	if c := r.State().Current; c.Round != 2 || c.Status != "running" || len(c.Turns) != 1 {
		t.Fatalf("after round 1: %+v", c)
	}
	// The chair is handed the decision once it's ready.
	r.pump()
	if told := fw.told["wmeeting-1"]; !strings.Contains(told[len(told)-1], "Round 2 of 2, writing the decision") {
		t.Fatalf("chair told %q", told[len(told)-1])
	}
	work() // round 2: the decision
	c := r.State().Current
	if c.Status != "done" || c.Preview == nil || *c.Preview != "notes\n" {
		t.Fatalf("not done: %+v", c)
	}
	if _, err := os.Stat(filepath.Join(data, "meetings", c.Id, "output-pick-a-cache.md")); err != nil {
		t.Error("the output wasn't kept with the floor's state")
	}
	if r.Clear("ada") != "" || len(fw.List()) != 0 || r.State().Current != nil || len(r.State().Past) != 1 {
		t.Fatal("clearing the room")
	}
	if !strings.Contains(r.State().Past[0].Summary, "✅ docs/decisions/pick-a-cache.md") {
		t.Errorf("summary %q", r.State().Past[0].Summary)
	}
	time.Sleep(10 * time.Millisecond)
}

func TestSlugifyAndOutput(t *testing.T) {
	if got := Slugify("Pick a Café!  now", 40); got != "pick-a-cafe-now" {
		t.Errorf("slug %q", got)
	}
	if got := Slugify("!!!", 40); got != "meeting" {
		t.Errorf("slug %q", got)
	}
	if OutputProblem(".meeting/x.md") == "" || OutputProblem("/x.md") == "" || OutputProblem("docs/x.md") != "" {
		t.Error("output checks")
	}
	if got := numbered([]string{"Eng", "eng", "Lead"}); strings.Join(got, ",") != "Eng 1,eng 2,Lead" {
		t.Errorf("numbered %v", got)
	}
	if fmtCost(1234.5) != "$1,234.50" || fmtTokens(12500) != "13k" || fmtTokens(1250000) != "1.25M" {
		t.Error("formats")
	}
}
