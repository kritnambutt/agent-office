package queue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/workers"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

// fakeWorkers is a floor with seats desk-1 and desk-2 only.
type fakeWorkers struct {
	mu      sync.Mutex
	workers []protocol.WorkerInfo
	hired   []workers.Hire
	n       int
}

func (f *fakeWorkers) DefaultProvider() string { return "claude" }
func (f *fakeWorkers) OfficeDefault() protocol.AgentChoice {
	return protocol.AgentChoice{Provider: "claude"}
}
func (f *fakeWorkers) List() []protocol.WorkerInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.WorkerInfo(nil), f.workers...)
}
func (f *fakeWorkers) FreeSeat() (workers.Seat, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range []string{"desk-1", "desk-2"} {
		taken := false
		for _, w := range f.workers {
			taken = taken || w.DeskId == d
		}
		if !taken {
			s, _ := workers.SeatByID(d)
			return s, true
		}
	}
	return workers.Seat{}, false
}
func (f *fakeWorkers) Spawn(h workers.Hire) (protocol.WorkerInfo, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	w := protocol.WorkerInfo{Id: "w" + string(rune('0'+f.n)), Name: []string{"", "Pixel", "Byte", "Nova"}[f.n%4], DeskId: h.DeskID, Status: "starting", Viewers: []string{}}
	f.workers = append(f.workers, w)
	f.hired = append(f.hired, h)
	return w, ""
}
func (f *fakeWorkers) Kill(id string) (protocol.WorkerInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, w := range f.workers {
		if w.Id == id {
			f.workers = append(f.workers[:i], f.workers[i+1:]...)
			return w, true
		}
	}
	return protocol.WorkerInfo{}, false
}
func (f *fakeWorkers) SendHome(protocol.WorkerInfo, worktrees.Cleanup, string) (string, string) {
	return "", ""
}
func (f *fakeWorkers) Trees() *worktrees.Trees { return worktrees.New(os.TempDir(), "") }

func (f *fakeWorkers) set(id string, status protocol.WorkerStatus) protocol.WorkerInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.workers {
		if f.workers[i].Id == id {
			f.workers[i].Status = status
			return f.workers[i]
		}
	}
	return protocol.WorkerInfo{}
}

type events struct {
	mu      sync.Mutex
	toasts  []string
	emptied int
	claimed []int
}

func (e *events) ClaimIssue(issue int, _ string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.claimed = append(e.claimed, issue)
}
func (e *events) RefreshGitHub() {}

func (e *events) Update(protocol.QueueState) {}
func (e *events) Toast(text, _ string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.toasts = append(e.toasts, text)
}
func (e *events) Emptied() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.emptied++
}

func (e *events) has(t *testing.T, text string) {
	t.Helper()
	for range 200 {
		e.mu.Lock()
		for _, x := range e.toasts {
			if x == text {
				e.mu.Unlock()
				return
			}
		}
		e.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no toast %q in %q", text, e.toasts)
}

func TestSeatsFinishesAndRecycles(t *testing.T) {
	dir := t.TempDir()
	fw, ev := &fakeWorkers{}, &events{}
	q := Open(Options{DataDir: dir, Workers: fw, Events: ev})
	defer q.Shutdown()
	q.SetLimit(0)
	for _, p := range []string{"one", "two", "three"} {
		if err := q.Add(p, "ada", "", 0, "", nil, "", ""); err != "" {
			t.Fatal(err)
		}
	}
	if err := q.Add("x", "ada", "", 0, "nope", nil, "", ""); err != "Unknown agent provider" {
		t.Fatal(err)
	}
	if err := q.Add(" \r\n ", "ada", "", 0, "", nil, "", ""); err != "Empty task" {
		t.Fatal(err)
	}
	q.SetLimit(99)
	if got := q.State().MaxWorkers; got != float64(workers.SeatCount()) {
		t.Fatal(got)
	}
	// Two desks: two tasks seated, the third waits.
	s := q.State()
	if s.Tasks[0].Status != "running" || s.Tasks[1].Status != "running" || s.Tasks[2].Status != "queued" || len(fw.hired) != 2 {
		t.Fatalf("%+v", s.Tasks)
	}
	if fw.hired[0].By != "ada (queue)" || fw.hired[0].Prompt != "one" || fw.hired[0].Worktree {
		t.Fatalf("%+v", fw.hired[0])
	}
	ev.has(t, "📋 Pixel sat down at Desk 1 to work on “one”")
	if err := q.Remove(s.Tasks[0].Id); err != "Pixel is on it — send the worker home to stop it" {
		t.Fatal(err)
	}
	// The first finishes: its desk goes to the third task, its worker sent home to make room.
	q.OnWorker(fw.set("w1", "done"))
	ev.has(t, "📋 Pixel finished “one”")
	ev.has(t, "📋 Pixel went home after “one” to make room for the next task")
	s = q.State()
	if s.Tasks[2].Status != "running" || deref(s.Tasks[2].WorkerName) != "Nova" || fw.hired[2].DeskID != "desk-1" {
		t.Fatalf("%+v %+v", s.Tasks[2], fw.hired)
	}
	// The second stops short; the third is sent home.
	q.OnWorker(fw.set("w2", "exited"))
	ev.has(t, "📋 Byte stopped before finishing “two” — requeue it from the queue board")
	fw.Kill("w3")
	q.OnWorkerGone("w3")
	s = q.State()
	if deref(s.Tasks[1].Outcome) != "exited" || deref(s.Tasks[2].Outcome) != "killed" || ev.emptied != 0 {
		t.Fatalf("%+v", s.Tasks)
	}
	if err := q.Retry(s.Tasks[1].Id); err != "" {
		t.Fatal(err)
	}
	q.Clear()
	if s := q.State(); len(s.Tasks) != 1 || s.Tasks[0].Title != "two" {
		t.Fatalf("%+v", s.Tasks)
	}
}

func TestRestoreAndLabels(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("é", 50)
	saved := `{"maxWorkers": 2.7, "tasks": [
		{"id": "a", "title": "` + long + `", "prompt": "p", "status": "running", "provider": "codex", "model": "", "workerName": "Pixel"},
		{"id": "b", "title": "t", "prompt": "p", "issue": 7, "provider": "bogus", "effort": "high"},
		{"title": "no id", "prompt": "p"}
	]}`
	os.WriteFile(filepath.Join(dir, "queue.json"), []byte(saved), 0o600)
	fw, ev := &fakeWorkers{}, &events{}
	q := Open(Options{DataDir: dir, Workers: fw, Events: ev, HiringPaused: func() string { return "spent" }})
	defer q.Shutdown()
	s := q.State()
	if s.MaxWorkers != 2 || len(s.Tasks) != 2 {
		t.Fatalf("%+v", s)
	}
	a, b := s.Tasks[0], s.Tasks[1]
	if a.Status != "done" || deref(a.Outcome) != "exited" || deref(a.Error) != "The office restarted while it was running" || a.AddedBy != "?" || a.AddedAt == 0 {
		t.Fatalf("%+v", a)
	}
	if string(*b.Provider) != "claude" || b.Effort == nil || *b.Effort != "high" || b.Status != "queued" {
		t.Fatalf("%+v", b)
	}
	if l := label(&a); l != "“"+strings.Repeat("é", 39)+"…”" {
		t.Fatal(l)
	}
	if l := label(&b); l != "#7" {
		t.Fatal(l)
	}
	if err := q.Add("again", "ada", "", 7, "", nil, "", ""); err != "Issue #7 is already on the queue" {
		t.Fatal(err)
	}
	// Hiring is paused: nobody is seated.
	q.Pump()
	if len(fw.hired) != 0 {
		t.Fatal("seated while hiring is paused")
	}
	// What it saves reads back the same.
	q.Shutdown()
	var back struct {
		MaxWorkers int                  `json:"maxWorkers"`
		Tasks      []protocol.QueueTask `json:"tasks"`
	}
	q.mu.Lock()
	q.persist()
	q.mu.Unlock()
	data, _ := os.ReadFile(filepath.Join(dir, "queue.json"))
	if err := json.Unmarshal(data, &back); err != nil || back.MaxWorkers != 2 || len(back.Tasks) != 2 {
		t.Fatalf("%s %v", data, err)
	}
}

func TestIssuesAndPullRequests(t *testing.T) {
	fw, ev := &fakeWorkers{}, &events{}
	q := Open(Options{DataDir: t.TempDir(), Workers: fw, Events: ev})
	defer q.Shutdown()
	q.SetLimit(0)
	for _, issue := range []int{7, 8} {
		if err := q.Add("fix it", "ada", "", issue, "", nil, "", ""); err != "" {
			t.Fatal(err)
		}
	}
	// A closed issue's waiting task comes off; one that isn't on the queue is nothing to drop.
	if !q.DropIssue(8) || q.DropIssue(8) || len(q.State().Tasks) != 1 {
		t.Fatalf("%+v", q.State().Tasks)
	}
	q.SetLimit(1)
	q.out.Close()
	if ev.claimed == nil || ev.claimed[0] != 7 {
		t.Fatalf("seating issue #7's task didn't claim it: %v", ev.claimed)
	}
	started := *q.State().Tasks[0].StartedAt
	at := func(ms float64) string { return time.UnixMilli(int64(ms)).UTC().Format(time.RFC3339) }
	q.OnPulls([]protocol.GhPull{
		{Number: 1, State: "OPEN", Title: "old", Closes: []float64{7}, CreatedAt: at(started - 3_600_000)},
		{Number: 2, State: "OPEN", IsDraft: true, Title: "fix", Url: "u2", Closes: []float64{7}, CreatedAt: at(started + 1000)},
	})
	pr := q.State().Tasks[0].Pr
	if pr == nil || pr.Number != 2 || pr.State != "DRAFT" {
		t.Fatalf("linked %+v, want the draft opened since it started", pr)
	}
}
