// Package queue is a floor's 📋 task queue (src/server/queue.ts): tasks (GitHub issues or free
// text) wait in order, and whenever a desk is free and fewer than its limit are running, the next
// one is seated as a worker in a worktree of its own. A running task finishes when its worker ends
// its turn, stops, or is sent home. Finished workers stay at their desks to be looked at, until the
// queue needs the desk for the next task.
package queue

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/providers"
	"github.com/kritnambutt/agent-office/internal/serial"
	"github.com/kritnambutt/agent-office/internal/shared"
	"github.com/kritnambutt/agent-office/internal/workers"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

// DefaultMaxWorkers is how many workers a new floor's queue keeps busy at once.
const DefaultMaxWorkers = 3

const (
	maxTasks  = 100
	pumpEvery = 10 * time.Second
)

// finished: a worker in one of these states is done with its task, and can make room for the next.
var finished = []protocol.WorkerStatus{"done", "exited", "offline"}

// Workers is what the queue needs of the floor's workers (workers.Manager).
type Workers interface {
	DefaultProvider() string
	// OfficeDefault is the worker, model and effort a task starts on when it picks none.
	OfficeDefault() protocol.AgentChoice
	List() []protocol.WorkerInfo
	FreeSeat() (workers.Seat, bool)
	Spawn(h workers.Hire) (protocol.WorkerInfo, string)
	Kill(id string) (protocol.WorkerInfo, bool)
	SendHome(info protocol.WorkerInfo, cleanup worktrees.Cleanup, landed string) (note, errText string)
	Trees() *worktrees.Trees
}

// Events is what the queue tells the office, one at a time and in order, on a goroutine of its own.
type Events interface {
	Update(state protocol.QueueState)
	Toast(text, level string)
	// Emptied: the last task on the queue just finished, done: nothing is left queued or running.
	Emptied()
	// ClaimIssue marks the issue taken, on the board at once and on GitHub (as owner, when it's an
	// account's task), which keeps it In progress; it says itself when it can't.
	ClaimIssue(issue int, owner string)
	// RefreshGitHub asks GitHub for fresh pull requests, to pick up the one a worker just opened.
	RefreshGitHub()
}

// Options are a floor's queue's settings.
type Options struct {
	DataDir string
	Workers Workers
	// Worktree seats workers in their own git worktree (only when the project is a git checkout).
	Worktree bool
	Events   Events
	// HiringPaused says why no workers may be hired right now (today's budget is spent), if so.
	HiringPaused func() string
	// Room is how many more workers the office has room for under its worker limit (math.MaxInt
	// without one). Nil for no limit.
	Room func() int
	// WorktreeNote is what's added after a task that runs in its own worktree ('queue.worktree'):
	// "" for nothing. Nil for the default.
	WorktreeNote func() string
}

// Queue is a floor's task queue.
type Queue struct {
	o          Options
	statePath  string
	out        *serial.Queue
	stop       chan struct{}
	mu         sync.Mutex
	tasks      []*protocol.QueueTask
	maxWorkers int
	// Set on shutdown: the workers' exit events must not seat anyone into a dying office.
	stopped    bool
	lastStatus map[string]protocol.WorkerStatus
}

// Open opens a floor's queue, with the tasks queue.json kept.
func Open(o Options) *Queue {
	q := &Queue{o: o, statePath: filepath.Join(o.DataDir, "queue.json"), out: serial.New(), stop: make(chan struct{}),
		maxWorkers: DefaultMaxWorkers, lastStatus: map[string]protocol.WorkerStatus{}}
	q.restore()
	go q.loop()
	return q
}

func (q *Queue) loop() {
	t := time.NewTicker(pumpEvery)
	defer t.Stop()
	for {
		select {
		case <-q.stop:
			return
		case <-t.C:
			q.Pump()
		}
	}
}

// State is the queue as the office shows it.
func (q *Queue) State() protocol.QueueState {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.state()
}

func (q *Queue) state() protocol.QueueState {
	tasks := make([]protocol.QueueTask, len(q.tasks))
	for i, t := range q.tasks {
		tasks[i] = *t
	}
	return protocol.QueueState{Tasks: tasks, MaxWorkers: float64(q.maxWorkers)}
}

// Add queues a task; with no provider, it runs on the office's default worker. owner is the account
// adding it. It returns what's wrong, if anything.
func (q *Queue) Add(prompt, by, title string, issue int, provider string, model *string, effort protocol.AgentEffort, owner string) string {
	if provider == "" {
		d := q.o.Workers.OfficeDefault()
		provider, model, effort = string(d.Provider), d.Model, ""
		if d.Effort != nil {
			effort = *d.Effort
		}
	}
	if !slices.Contains(shared.AgentProviders, provider) || (provider == "custom" && q.o.Workers.DefaultProvider() != "custom") {
		return "Unknown agent provider"
	}
	if err := providers.ValidateModel("agent", provider, model); err != "" {
		return err
	}
	if err := providers.ValidateEffort("agent", provider, string(effort)); err != "" {
		return err
	}
	clean := jsTrim(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(prompt))
	if clean == "" {
		return "Empty task"
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if issue > 0 && slices.ContainsFunc(q.tasks, func(t *protocol.QueueTask) bool {
		return t.Issue != nil && int(*t.Issue) == issue && t.Status != "done"
	}) {
		return "Issue #" + strconv.Itoa(issue) + " is already on the queue"
	}
	if q.open() >= maxTasks {
		return "The queue is full (" + strconv.Itoa(maxTasks) + " tasks)"
	}
	if title = jsTrim(title); title == "" {
		title = firstLine(clean)
	}
	p := protocol.AgentProvider(provider)
	t := &protocol.QueueTask{Id: newID(), Provider: &p, Title: cut(title, 120), Prompt: clean, AddedBy: by, AddedAt: now(), Status: "queued"}
	if model != nil && providers.TakesModel(provider) {
		m := *model
		t.Model = &m
	}
	if effort != "" && providers.TakesEffort(provider) {
		t.Effort = &effort
	}
	if issue > 0 {
		n := float64(issue)
		t.Issue = &n
	}
	if owner != "" {
		t.Owner = &owner
	}
	q.tasks = append(q.tasks, t)
	q.changed()
	q.pump()
	return ""
}

// open is how many tasks aren't done.
func (q *Queue) open() int {
	n := 0
	for _, t := range q.tasks {
		if t.Status != "done" {
			n++
		}
	}
	return n
}

func (q *Queue) find(id string) int {
	return slices.IndexFunc(q.tasks, func(t *protocol.QueueTask) bool { return t.Id == id })
}

// Remove takes a task off the queue, unless a worker is on it.
func (q *Queue) Remove(id string) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.find(id)
	if i < 0 {
		return "No such task"
	}
	if t := q.tasks[i]; t.Status == "running" {
		who := "Its worker"
		if t.WorkerName != nil {
			who = *t.WorkerName
		}
		return who + " is on it — send the worker home to stop it"
	}
	q.tasks = slices.Delete(q.tasks, i, i+1)
	q.changed()
	q.pump()
	return ""
}

// Move moves a queued task one place up (-1) or down (+1) among the queued tasks.
func (q *Queue) Move(id string, delta int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var queued []int
	for i, t := range q.tasks {
		if t.Status == "queued" {
			queued = append(queued, i)
		}
	}
	i := slices.IndexFunc(queued, func(k int) bool { return q.tasks[k].Id == id })
	j := i + delta
	if i < 0 || j < 0 || j >= len(queued) {
		return
	}
	a, b := queued[i], queued[j]
	q.tasks[a], q.tasks[b] = q.tasks[b], q.tasks[a]
	q.changed()
	q.pump()
}

// Retry puts a finished task back at the end of the queue.
func (q *Queue) Retry(id string) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.find(id)
	if i < 0 {
		return "No such task"
	}
	t := q.tasks[i]
	if t.Status != "done" {
		return "That task is still on the queue"
	}
	if t.Issue != nil && slices.ContainsFunc(q.tasks, func(x *protocol.QueueTask) bool {
		return x != t && x.Issue != nil && *x.Issue == *t.Issue && x.Status != "done"
	}) {
		return "Issue #" + strconv.Itoa(int(*t.Issue)) + " is already on the queue"
	}
	q.tasks = slices.Delete(q.tasks, i, i+1)
	q.tasks = append(q.tasks, &protocol.QueueTask{Id: t.Id, Provider: t.Provider, Model: t.Model, Effort: t.Effort, Issue: t.Issue, Title: t.Title,
		Prompt: t.Prompt, AddedBy: t.AddedBy, Owner: t.Owner, AddedAt: now(), Status: "queued"})
	q.changed()
	q.pump()
	return ""
}

// DropIssue takes a closed issue's waiting task off the queue (a running one carries on). It says
// whether there was one.
func (q *Queue) DropIssue(issue int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.tasks, func(t *protocol.QueueTask) bool {
		return t.Issue != nil && int(*t.Issue) == issue && t.Status == "queued"
	})
	if i < 0 {
		return false
	}
	q.tasks = slices.Delete(q.tasks, i, i+1)
	q.changed()
	return true
}

// OnPulls links each task that's under way or done to its pull request: the one from its branch,
// else one that closes its issue and was opened since it started.
func (q *Queue) OnPulls(pulls []protocol.GhPull) {
	q.mu.Lock()
	defer q.mu.Unlock()
	changed := false
	for _, t := range q.tasks {
		if t.Status == "queued" {
			continue
		}
		since := t.AddedAt
		if t.StartedAt != nil {
			since = *t.StartedAt
		}
		since -= 60_000
		ownBranch := func(p protocol.GhPull) bool { return t.Branch != nil && p.HeadRefName == *t.Branch }
		var match *protocol.GhPull
		for i := range pulls {
			p := &pulls[i]
			closes := t.Issue != nil && slices.Contains(p.Closes, *t.Issue) && float64(parseTime(p.CreatedAt)) >= since
			if !ownBranch(*p) && !closes {
				continue
			}
			// Its own branch's first, then the newest.
			if match == nil || (ownBranch(*p) && !ownBranch(*match)) || (ownBranch(*p) == ownBranch(*match) && p.CreatedAt > match.CreatedAt) {
				match = p
			}
		}
		if match == nil {
			continue
		}
		state := match.State
		if match.IsDraft {
			state = "DRAFT"
		}
		pr := &protocol.QueueTaskPr{Number: match.Number, Url: match.Url, State: state, Title: match.Title}
		if t.Pr != nil && *t.Pr == *pr {
			continue
		}
		t.Pr = pr
		changed = true
	}
	if changed {
		q.changed()
	}
}

// parseTime is Date.parse: ms, or NaN (never at or after anything) when it isn't a time.
func parseTime(s string) float64 {
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return math.NaN()
	}
	return float64(at.UnixMilli())
}

// Clear forgets the finished tasks.
func (q *Queue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	before := len(q.tasks)
	q.tasks = slices.DeleteFunc(q.tasks, func(t *protocol.QueueTask) bool { return t.Status == "done" })
	if len(q.tasks) != before {
		q.changed()
	}
}

// SetLimit sets how many workers the queue keeps busy at once; 0 pauses it.
func (q *Queue) SetLimit(n float64) {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return
	}
	v := int(math.Max(0, math.Min(float64(workers.SeatCount()), math.Floor(n))))
	q.mu.Lock()
	defer q.mu.Unlock()
	if v == q.maxWorkers {
		return
	}
	q.maxWorkers = v
	q.changed()
	q.pump()
}

// OnWorker: a worker changed. Cheap unless its status moved, which can free a slot or finish a task.
func (q *Queue) OnWorker(info protocol.WorkerInfo) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// It switched to a branch of its own: its task's pull request comes from there.
	if info.Worktree != nil {
		branch := info.Worktree.Branch
		moved := false
		for _, t := range q.tasks {
			if t.WorkerId != nil && *t.WorkerId == info.Id && t.Branch != nil && *t.Branch != branch {
				t.Branch = &branch
				moved = true
			}
		}
		if moved {
			q.changed()
		}
	}
	if s, ok := q.lastStatus[info.Id]; ok && s == info.Status {
		return
	}
	q.lastStatus[info.Id] = info.Status
	q.pump()
}

// OnWorkerGone: a worker went home.
func (q *Queue) OnWorkerGone(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.lastStatus, id)
	q.pump()
}

// Pump finishes tasks whose worker stopped, then seats queued tasks while there's room.
func (q *Queue) Pump() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pump()
}

func (q *Queue) pump() {
	if q.stopped {
		return
	}
	q.reconcile()
	q.seat()
}

// Shutdown stops the queue seating anyone; what it said already still goes out.
func (q *Queue) Shutdown() {
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return
	}
	q.stopped = true
	q.mu.Unlock()
	close(q.stop)
	q.out.Close()
}

func (q *Queue) reconcile() {
	byID := map[string]protocol.WorkerInfo{}
	for _, w := range q.o.Workers.List() {
		byID[w.Id] = w
	}
	changed, done := false, false
	for _, t := range q.tasks {
		if t.Status != "running" || t.WorkerId == nil {
			continue
		}
		w, ok := byID[*t.WorkerId]
		switch {
		case !ok:
			q.finish(t, "killed")
		case slices.Contains(finished, w.Status):
			outcome := "exited"
			if w.Status == "done" {
				outcome = "done"
			}
			done = q.finish(t, outcome) || done
		default:
			continue
		}
		changed = true
	}
	if !changed {
		return
	}
	q.changed()
	// A task finishing is what empties the queue; removing or clearing tasks doesn't count.
	if done && !slices.ContainsFunc(q.tasks, func(t *protocol.QueueTask) bool { return t.Status != "done" }) {
		q.emit(func(e Events) { e.Emptied() })
	}
}

// finish says whether the task got done (rather than stopping short).
func (q *Queue) finish(t *protocol.QueueTask, outcome string) bool {
	t.Status = "done"
	t.Outcome = &outcome
	at := now()
	t.FinishedAt = &at
	who := "Its worker"
	if t.WorkerName != nil {
		who = *t.WorkerName
	}
	switch outcome {
	case "done":
		q.toast("📋 "+who+" finished "+label(t), "info")
		// The worker most likely just opened the PR; go and link it.
		q.emit(func(e Events) { e.RefreshGitHub() })
	case "exited":
		q.toast("📋 "+who+" stopped before finishing "+label(t)+" — requeue it from the queue board", "warn")
	}
	return outcome == "done"
}

// busy is the queue's own tasks at work: the slots under its limit. Workers hired by hand, board
// agents and meetings don't hold one.
func (q *Queue) busy() int {
	n := 0
	for _, t := range q.tasks {
		if t.Status == "running" {
			n++
		}
	}
	return n
}

type pick struct {
	t *protocol.QueueTask
	w protocol.WorkerInfo
}

// recyclable is the finished worker recycleDesk would send home, if there is one: one the queue
// hired whose task is finished and whose terminal nobody has open. Workers with a linked PR go
// first, since their work is delivered.
func (q *Queue) recyclable() (pick, bool) {
	byID := map[string]protocol.WorkerInfo{}
	for _, w := range q.o.Workers.List() {
		byID[w.Id] = w
	}
	var picks []pick
	for _, t := range q.tasks {
		if t.Status != "done" || t.WorkerId == nil {
			continue
		}
		if w, ok := byID[*t.WorkerId]; ok && slices.Contains(finished, w.Status) && len(w.Viewers) == 0 {
			picks = append(picks, pick{t, w})
		}
	}
	if len(picks) == 0 {
		return pick{}, false
	}
	sort.SliceStable(picks, func(i, j int) bool {
		a, b := picks[i].t, picks[j].t
		if (a.Pr != nil) != (b.Pr != nil) {
			return a.Pr != nil
		}
		return deref(a.FinishedAt) < deref(b.FinishedAt)
	})
	return picks[0], true
}

// recycleDesk: no desk or bean bag is free, so a worker the queue hired whose task is finished goes
// home (see recyclable), and its seat is the next task's.
func (q *Queue) recycleDesk() string {
	p, ok := q.recyclable()
	if !ok {
		return ""
	}
	gone, _ := q.o.Workers.Kill(p.w.Id)
	q.toast("📋 "+p.w.Name+" went home after "+label(p.t)+" to make room for the next task", "info")
	go func() {
		note, err := q.o.Workers.SendHome(gone, "", "")
		if note != "" {
			q.toast(note, "info")
		}
		if err != "" {
			q.toast(err, "warn")
		}
	}()
	return p.w.DeskId
}

func (q *Queue) seat() {
	changed := false
	for _, t := range q.tasks {
		if t.Status != "queued" {
			continue
		}
		if q.busy() >= q.maxWorkers {
			break
		}
		// A spent budget holds the queue instead of failing every task; the pump seats them once hiring resumes.
		if q.o.HiringPaused != nil && q.o.HiringPaused() != "" {
			break
		}
		// So does an office at its worker limit (--max-workers), unless one of the queue's own finished
		// workers going home makes room. Over the limit (it was just lowered), it waits for people to send some home.
		room := math.MaxInt
		if q.o.Room != nil {
			room = q.o.Room()
		}
		if room < 0 {
			break
		}
		seat, free := q.o.Workers.FreeSeat()
		free = free && room > 0
		if !free {
			if _, ok := q.recyclable(); !ok {
				break
			}
		}
		// Its worktree starts from what's on GitHub now, PRs merged since included: fetch that
		// first, and come back to seat it once it's in.
		if trees := q.o.Workers.Trees(); q.o.Worktree && trees.Stale() {
			go func() {
				trees.Fetch()
				q.Pump()
			}()
			break
		}
		desk := seat.ID
		if !free {
			if desk = q.recycleDesk(); desk == "" {
				break
			}
		}
		prompt := t.Prompt
		if q.o.Worktree {
			note := shared.QueueWorktreePrompt
			if q.o.WorktreeNote != nil {
				note = q.o.WorktreeNote()
			}
			if note != "" {
				prompt += "\n\n" + note
			}
		}
		provider := q.o.Workers.DefaultProvider()
		if t.Provider != nil {
			provider = string(*t.Provider)
		}
		h := workers.Hire{DeskID: desk, By: t.AddedBy + " (queue)", Prompt: prompt, Kind: "agent", Provider: provider, Model: t.Model, Worktree: q.o.Worktree}
		if t.Effort != nil {
			h.Effort = *t.Effort
		}
		if t.Owner != nil {
			h.Owner = *t.Owner
		}
		r, err := q.o.Workers.Spawn(h)
		changed = true
		at := now()
		if err != "" {
			failed := "failed"
			t.Status, t.Outcome, t.Error, t.FinishedAt = "done", &failed, &err, &at
			q.toast("📋 Couldn't start "+label(t)+": "+err, "error")
			continue
		}
		id, name := r.Id, r.Name
		t.Status, t.WorkerId, t.WorkerName, t.StartedAt, t.Error = "running", &id, &name, &at, nil
		t.Branch = nil
		if r.Worktree != nil {
			branch := r.Worktree.Branch
			t.Branch = &branch
		}
		q.lastStatus[r.Id] = r.Status
		where := "a desk"
		if s, ok := workers.SeatByID(desk); ok {
			where = s.Label
		}
		q.toast("📋 "+r.Name+" sat down at "+where+" to work on "+label(t), "info")
		if t.Issue != nil {
			issue, owner := int(*t.Issue), ""
			if t.Owner != nil {
				owner = *t.Owner
			}
			q.emit(func(e Events) { e.ClaimIssue(issue, owner) })
		}
	}
	if changed {
		q.changed()
	}
}

func (q *Queue) toast(text, level string) {
	q.emit(func(e Events) { e.Toast(text, level) })
}

func (q *Queue) emit(f func(Events)) {
	if ev := q.o.Events; ev != nil {
		q.out.Push(func() { f(ev) })
	}
}

func (q *Queue) changed() {
	q.persist()
	state := q.state()
	q.emit(func(e Events) { e.Update(state) })
}

type saved struct {
	MaxWorkers int                   `json:"maxWorkers"`
	Tasks      []*protocol.QueueTask `json:"tasks"`
}

func (q *Queue) persist() {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	tasks := q.tasks
	if tasks == nil {
		tasks = []*protocol.QueueTask{}
	}
	if enc.Encode(saved{q.maxWorkers, tasks}) != nil {
		return
	}
	// Disk issues shouldn't take the office down.
	_ = os.WriteFile(q.statePath, bytes.TrimRight(b.Bytes(), "\n"), 0o600)
}

func (q *Queue) restore() {
	data, err := os.ReadFile(q.statePath)
	if err != nil {
		return
	}
	var s struct {
		MaxWorkers *float64          `json:"maxWorkers"`
		Tasks      []json.RawMessage `json:"tasks"`
	}
	if json.Unmarshal(data, &s) != nil {
		return // corrupt state file: start with an empty queue
	}
	if s.MaxWorkers != nil && !math.IsNaN(*s.MaxWorkers) && !math.IsInf(*s.MaxWorkers, 0) {
		q.maxWorkers = int(math.Max(0, math.Min(float64(workers.SeatCount()), math.Floor(*s.MaxWorkers))))
	}
	for _, raw := range s.Tasks {
		var t protocol.QueueTask
		var must struct {
			Id, Prompt, Title *string
			AddedAt           *float64
		}
		if json.Unmarshal(raw, &must) != nil || must.Id == nil || must.Prompt == nil || must.Title == nil {
			continue
		}
		_ = json.Unmarshal(raw, &t)
		provider := q.o.Workers.DefaultProvider()
		if t.Provider != nil && slices.Contains(shared.AgentProviders, string(*t.Provider)) {
			provider = string(*t.Provider)
		}
		p := protocol.AgentProvider(provider)
		t.Provider = &p
		t.Model = nonEmpty(providers.SavedModel(provider, deref(t.Model)))
		effort := providers.SavedEffort(provider, string(deref(t.Effort)))
		t.Effort = nil
		if effort != "" {
			e := protocol.AgentEffort(effort)
			t.Effort = &e
		}
		if t.AddedBy == "" {
			t.AddedBy = "?"
		}
		if t.Owner != nil && *t.Owner == "" {
			t.Owner = nil
		}
		if must.AddedAt == nil {
			t.AddedAt = now()
		}
		if t.Status != "running" && t.Status != "done" {
			t.Status = "queued"
		}
		// Whatever was running died with the old office process; its worker comes back asleep at best.
		if t.Status == "running" {
			exited, why, at := "exited", "The office restarted while it was running", now()
			t.Status, t.Outcome, t.FinishedAt, t.Error = "done", &exited, &at, &why
		}
		q.tasks = append(q.tasks, &t)
	}
}

func label(t *protocol.QueueTask) string {
	if t.Issue != nil {
		return "#" + strconv.Itoa(int(*t.Issue))
	}
	title := t.Title
	if len(utf16.Encode([]rune(title))) > 40 {
		title = cut(title, 39) + "…"
	}
	return "“" + title + "”"
}

// cut is s cut to n UTF-16 units, as JavaScript's slice does.
func cut(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n]))
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return jsTrim(line)
}

// jsTrim trims what JavaScript's String.prototype.trim does.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
			return true
		}
		return r >= 0x2000 && r <= 0x200a
	})
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func now() float64 { return float64(time.Now().UnixMilli()) }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
