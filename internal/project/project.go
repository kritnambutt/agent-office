// Package project runs a floor's /solo, /team and /swarm projects: a roster of
// roles, each an ordinary worker at a desk. The planner goes first; its plan unlocks the builders
// together, each in a worktree of its own; their last report unlocks the lead, who integrates and
// verifies. Each worker hands off with office-project, which reaches Report through the hook
// server. One run per floor, kept in project-command.json.
package project

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/agyswarm"
	"github.com/kritnambutt/hive-deck/internal/board"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/serial"
	"github.com/kritnambutt/hive-deck/internal/workers"
	"github.com/kritnambutt/hive-deck/internal/worktrees"
)

// Workers is what a project needs of the floor's workers (workers.Manager).
type Workers interface {
	Spawn(h workers.Hire) (protocol.WorkerInfo, string)
	Get(id string) (protocol.WorkerInfo, bool)
	FreeSeat() (workers.Seat, bool)
	FreeSeats() int
	Installed(list []protocol.AgentProvider) []protocol.AgentProvider
	Trees() *worktrees.Trees
	// Prompt sends a running worker more to do; it returns what's wrong, if anything.
	Prompt(id, text, by string) string
}

// Events is what a project tells the office, one at a time and in order, on a goroutine of its own.
type Events interface {
	Run(run protocol.ProjectRun)
	Toast(text, level string)
}

// Options are a floor's project's settings.
type Options struct {
	DataDir string
	Workers Workers
	// Providers is the floor's agent providers.
	Providers func() []protocol.AgentProvider
	// Git: the floor is a git checkout, so each worker gets a worktree of its own.
	Git    bool
	Events Events
	// HiringPaused says why no workers may be hired right now, if so.
	HiringPaused func() string
	// Room is how many more workers the office has room for under its worker limit (nil: no limit).
	Room func() int
	// Active says whether the account that started a run can still hire ("" for the shared
	// password, while it's on).
	Active func(owner string) bool
	// Open says whether the floor is still open.
	Open func() bool
	// Boards is where a team's or swarm's board is kept (board.Root); "" for none.
	Boards string
	// Failed hears each verifier's FAIL, with the run as it stood, so the office can learn from it.
	Failed func(run protocol.ProjectRun, verifier, report string)
	// Ended hears a run that has finished, passed or not.
	Ended func(run protocol.ProjectRun)
	// Seen is what the office last saw of a worker, by id, for its lane on a board (nil: no lanes,
	// no monitor).
	Seen func(id string) (board.Seen, bool)
	// Summarize sums up a board's new posts for its narrator (nil: no narrator).
	Summarize func(ctx context.Context, goal string, posts []agyswarm.Post) (string, error)
	// Watch is how often a running board is looked at (30 seconds when 0; never when negative, for
	// tests, which call Look).
	Watch time.Duration
	// Now is the clock, for tests.
	Now func() time.Time
	// Spent is what these workers have spent so far, in US dollars, for a run's budget (nil: no
	// budgets).
	Spent func(ids []string) float64
}

// Project is a floor's project runs.
type Project struct {
	o    Options
	file string
	out  *serial.Queue
	// kicks are the advances still going, for Settle.
	kicks sync.WaitGroup

	mu     sync.Mutex
	run    *protocol.ProjectRun
	owner  string
	hiring bool
	// board is the run's board, for a team or a swarm.
	board *board.Board
	// guidance is what the run's workflow tells every worker, after its brief.
	guidance string
	// notes are what a role hired again is told after its brief: what a verifier found.
	notes map[int]string
	// watch looks at a running board now and then (watch.go).
	watch *watcher
}

// Open opens a floor's projects, with the run project-command.json kept. Loading one never
// launches a worker: a hire that was interrupted waits for a retry.
func Open(o Options) *Project {
	p := &Project{o: o, file: filepath.Join(o.DataDir, "project-command.json"), out: serial.New()}
	var boardID string
	p.run, p.owner, boardID, p.guidance = p.load()
	if p.run != nil && boardID != "" && o.Boards != "" {
		p.board, _ = board.Open(o.Boards, boardID)
	}
	p.mu.Lock()
	p.watchLocked()
	p.mu.Unlock()
	return p
}

// Close stops telling the office anything.
func (p *Project) Close() {
	p.mu.Lock()
	p.stopWatching()
	p.mu.Unlock()
	p.out.Close()
}

// Settle waits for the hires under way, and for what they told the office.
func (p *Project) Settle() {
	p.kicks.Wait()
	done := make(chan struct{})
	p.out.Push(func() { close(done) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

// Installed is the CLIs a role can be given.
func (p *Project) Installed() []protocol.AgentProvider {
	return p.o.Workers.Installed(p.o.Providers())
}

// Run is the floor's latest run, if any.
func (p *Project) Run() *protocol.ProjectRun {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil {
		return nil
	}
	r := clone(*p.run)
	return &r
}

// Manages says whether account started the running project.
func (p *Project) Manages(account string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return account == p.owner
}

// Start starts a run of a checked request (see Read), as by and the account owner. guidance is
// what its workflow tells every worker ("" for none).
func (p *Project) Start(request protocol.ProjectRequest, by, owner, guidance string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != nil && p.run.Status == "running" {
		return "A project is already running on this floor."
	}
	if why := p.paused(); why != "" {
		return why
	}
	need := len(request.Roles)
	if request.Mode == "stages" {
		need = biggestStage(request.Roles)
	}
	if p.room() < need {
		return "Not enough free desks or worker capacity for this team."
	}
	p.owner, p.guidance = owner, guidance
	steps := make([]protocol.ProjectStep, len(request.Roles))
	for i, r := range request.Roles {
		steps[i] = protocol.ProjectStep{Provider: r.Provider, Model: r.Model, Effort: r.Effort, Role: r.Role, Focus: r.Focus, Kind: r.Kind, Stage: r.Stage, Ask: r.Ask, Approve: r.Approve, Back: r.Back}
	}
	p.notes = nil
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	p.run = &protocol.ProjectRun{Mode: request.Mode, Goal: request.Goal, Roles: steps, Id: hex.EncodeToString(b), By: by, Status: "running", Workflow: request.Workflow, Rounds: request.Rounds, Budget: request.Budget}
	p.board = nil
	if request.Mode != "solo" && request.Mode != "stages" && p.o.Boards != "" {
		if bd, err := board.Create(p.o.Boards, by+"'s "+string(request.Mode), request.Goal); err == nil {
			p.board = bd
			_, _ = bd.Post("office", "brief", boardBrief(p.run))
		} else {
			p.toast("Could not make the project's board: its workers work without one.", "warn")
		}
	}
	p.publish()
	p.watchLocked()
	p.kick()
	return ""
}

// Stop stops the running project: nobody else is hired for it.
func (p *Project) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil || p.run.Status != "running" {
		return
	}
	p.run.Status, p.run.Error = "stopped", nil
	p.stopWatching()
	p.publish()
}

// Retry tries the next hire again.
func (p *Project) Retry() { p.kick() }

// Report is a worker handing off its part, once. It returns what's wrong, if anything.
func (p *Project) Report(worker, text string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	run := p.run
	if run == nil || run.Status != "running" {
		return "No active project here."
	}
	i, fi := memberOf(run, worker)
	if fi >= 0 {
		return p.forkReport(run, fi, text)
	}
	if i < 0 {
		return "This worker has no assignment here."
	}
	step := &run.Roles[i]
	if step.Report != nil {
		return "Already handed off."
	}
	max := limitOf(run.Roles, i)
	planning := swarmPlans(run) && KindOf(run.Roles, i) == protocol.RoleKindPlan
	if planning {
		max = PlanJSONLimit
	}
	if jsTrim(text) == "" || units(text) > max || strings.ContainsRune(text, 0) {
		return "Send a handoff of 1 to " + strconv.Itoa(max) + " characters."
	}
	report := jsTrim(text)
	if planning {
		plan, why := ParsePlan(report, builderNames(run.Roles))
		if why != "" {
			return why
		}
		run.Plan = &plan
		report = PlanText(plan)
	}
	verifying := KindOf(run.Roles, i) == protocol.RoleKindVerify
	if verifying {
		v := verdictOf(report)
		if v == "" {
			return "Start your handoff with PASS or FAIL on its first line."
		}
		step.Verdict = &v
	}
	step.Report = &report
	if p.board != nil {
		_, _ = p.board.Post(step.Worker.Name, "handoff", cutBytes(report, board.MaxPost))
		p.board.Leave(step.Worker.Name)
	}
	if w, ok := p.o.Workers.Get(worker); ok && w.Worktree != nil && w.Worktree.Branch != "" {
		branch := w.Worktree.Branch
		step.Worker.Branch = &branch
	}
	switch {
	case staged(run):
		if verifying && step.Verdict != nil && *step.Verdict == "fail" && p.o.Failed != nil {
			r, who := clone(*run), step.Role
			p.out.Push(func() { p.o.Failed(r, who, report) })
		}
		p.stageHandedOff(run, i)
	case verifying:
		if step.Verdict != nil && *step.Verdict == "fail" && p.o.Failed != nil {
			r, who := clone(*run), step.Role
			p.out.Push(func() { p.o.Failed(r, who, report) })
		}
		p.checked(run)
	case len(indexes(run.Roles, protocol.RoleKindVerify)) > 0 && slices.Contains(fixers(run.Roles), i):
		p.recheck(run)
	}
	if run.Status == "running" && run.Waiting == nil && !slices.ContainsFunc(run.Roles, func(r protocol.ProjectStep) bool { return r.Report == nil }) {
		run.Status = "done"
		p.toast("All project reports received · J to review", "info")
	}
	if run.Status == "done" && p.o.Ended != nil {
		r := clone(*run)
		p.out.Push(func() { p.o.Ended(r) })
	}
	p.publish()
	if run.Error == nil {
		p.kick()
	}
	return ""
}

func (p *Project) kick() {
	p.kicks.Add(1)
	go func() {
		defer p.kicks.Done()
		p.advance()
	}()
}

// advance hires whoever is next: a plan unlocks the builders together, and only their last report
// unlocks integration.
func (p *Project) advance() {
	p.mu.Lock()
	run := p.run
	if run == nil || run.Status != "running" || p.hiring {
		p.mu.Unlock()
		return
	}
	todo, _ := next(run.Roles)
	if staged(run) {
		todo = nextStage(run)
		p.prompts(run, todo)
	}
	var waiting []int
	for _, i := range todo {
		if run.Roles[i].Worker == nil {
			waiting = append(waiting, i)
		}
	}
	if len(waiting) == 0 {
		p.mu.Unlock()
		return
	}
	p.hiring = true
	run.Error = nil
	p.mu.Unlock()
	// Each worktree starts from what's on GitHub now.
	if trees := p.o.Workers.Trees(); p.o.Git && trees.Stale() {
		trees.Fetch()
	}
	// Asked before taking the lock: the office takes its own lock first.
	open := p.o.Open == nil || p.o.Open()
	p.mu.Lock()
	defer p.mu.Unlock()
	defer func() {
		p.hiring = false
		if p.run == run {
			p.publish()
		} else {
			p.kick()
		}
	}()
	if p.run != run || run.Status != "running" || !open {
		return
	}
	if err := p.hire(run, waiting); err != nil && p.run == run && run.Status == "running" {
		why := err.Error()
		run.Error = &why
		p.toast("Project paused · J to retry", "warn")
	}
}

func (p *Project) hire(run *protocol.ProjectRun, waiting []int) error {
	if p.o.Active != nil && !p.o.Active(p.owner) {
		return errors.New("The hiring account is no longer active.")
	}
	if stopped, _ := p.checkBudget(run); stopped {
		return nil
	}
	if why := p.paused(); why != "" {
		return errors.New(why)
	}
	if p.room() < len(waiting) {
		return errors.New("Free up desks or increase the office worker limit.")
	}
	available := p.Installed()
	for _, i := range waiting {
		if r := run.Roles[i]; !slices.Contains(available, r.Provider) {
			return errors.New(string(r.Provider) + " is no longer installed.")
		}
	}
	var names []string
	for _, i := range waiting {
		r := &run.Roles[i]
		seat, ok := p.o.Workers.FreeSeat()
		if !ok {
			return errors.New("No free desk.")
		}
		prompt := Brief(run, i, p.o.Git)
		if note := p.notes[i]; note != "" {
			prompt += "\n\n" + note
			delete(p.notes, i)
		}
		if p.guidance != "" {
			prompt += "\n\nHow this kind of work is done here (" + deref(run.Workflow) + ")\n" + p.guidance
		}
		if p.board != nil {
			prompt += BoardNote
		}
		h := workers.Hire{DeskID: seat.ID, By: run.By, Prompt: prompt, Kind: "agent", Provider: string(r.Provider), Model: r.Model, Worktree: p.o.Git, Owner: p.owner}
		if r.Effort != nil {
			h.Effort = *r.Effort
		}
		w, err := p.o.Workers.Spawn(h)
		if err != "" {
			return errors.New(err)
		}
		r.Worker = &protocol.ProjectStepWorker{Id: w.Id, Name: w.Name}
		if w.Worktree != nil {
			branch := w.Worktree.Branch
			r.Worker.Branch = &branch
			if run.Mode != "solo" {
				_ = keepBriefing(w.Worktree.Path, prompt)
			}
		}
		names = append(names, w.Name+" as "+r.Role)
		if staged(run) && r.Ask != nil && *r.Ask {
			p.toast(w.Name+" ("+r.Role+") has questions for you: open its session to answer.", "info")
		}
		if p.board != nil {
			p.board.Join(w.Name, r.Role, deref(r.Model), r.Focus)
			_, _ = p.board.Post("office", "", w.Name+" joined as "+r.Role+".")
		}
	}
	p.toast("Project · "+strings.Join(names, ", "), "info")
	return nil
}

func (p *Project) paused() string {
	if p.o.HiringPaused == nil {
		return ""
	}
	return p.o.HiringPaused()
}

func (p *Project) toast(text, level string) {
	if ev := p.o.Events; ev != nil {
		p.out.Push(func() { ev.Toast(text, level) })
	}
}

// publish saves the run and shows it; p.mu is held.
func (p *Project) publish() {
	if p.run == nil {
		return
	}
	if p.save() != nil {
		p.toast("Could not save project progress to disk.", "warn")
	}
	if ev := p.o.Events; ev != nil {
		run := clone(*p.run)
		p.out.Push(func() { ev.Run(run) })
	}
}

type saved struct {
	Run      *protocol.ProjectRun `json:"run"`
	Owner    string               `json:"owner,omitempty"`
	Board    string               `json:"board,omitempty"`
	Guidance string               `json:"guidance,omitempty"`
}

func (p *Project) save() error {
	s := saved{Run: p.run, Owner: p.owner, Guidance: p.guidance}
	if p.board != nil {
		s.Board = p.board.ID
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	temp := p.file + "." + hex.EncodeToString(b)
	f, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Close()
	} else {
		f.Close()
	}
	if err == nil {
		err = os.Rename(temp, p.file)
	}
	if err != nil {
		os.Remove(temp)
	}
	return err
}

// load is the run project-command.json kept, checked as a new request is: never arbitrary fields
// from disk.
func (p *Project) load() (*protocol.ProjectRun, string, string, string) {
	data, err := os.ReadFile(p.file)
	if err != nil {
		return nil, "", "", ""
	}
	var s struct {
		Run      map[string]any `json:"run"`
		Owner    any            `json:"owner"`
		Board    string         `json:"board"`
		Guidance string         `json:"guidance"`
	}
	if json.Unmarshal(data, &s) != nil || s.Run == nil {
		return nil, "", "", ""
	}
	owner := ""
	if s.Owner != nil {
		o, ok := s.Owner.(string)
		if !ok || o == "" {
			return nil, "", "", ""
		}
		owner = o
	}
	request, why := Read(s.Run, p.o.Providers())
	by, okBy := s.Run["by"].(string)
	id, okID := s.Run["id"].(string)
	status, _ := s.Run["status"].(string)
	if why != "" || !okBy || !okID || !slices.Contains([]string{"running", "done", "stopped"}, status) {
		return nil, "", "", ""
	}
	raw, _ := s.Run["roles"].([]any)
	steps := make([]protocol.ProjectStep, len(request.Roles))
	for i, r := range request.Roles {
		steps[i] = protocol.ProjectStep{Provider: r.Provider, Model: r.Model, Effort: r.Effort, Role: r.Role, Focus: r.Focus, Kind: r.Kind, Stage: r.Stage, Ask: r.Ask, Approve: r.Approve, Back: r.Back}
		m, _ := raw[i].(map[string]any)
		if w, has := m["worker"]; has && w != nil {
			wm, _ := w.(map[string]any)
			wid, ok1 := wm["id"].(string)
			name, ok2 := wm["name"].(string)
			if !ok1 || !ok2 {
				return nil, "", "", ""
			}
			steps[i].Worker = &protocol.ProjectStepWorker{Id: wid, Name: name}
			if b, ok := wm["branch"].(string); ok {
				steps[i].Worker.Branch = &b
			}
		}
		if rep, has := m["report"]; has && rep != nil {
			text, ok := rep.(string)
			if steps[i].Worker == nil || !ok || jsTrim(text) == "" || units(text) > limitOf(steps, i) || strings.ContainsRune(text, 0) {
				return nil, "", "", ""
			}
			steps[i].Report = &text
		}
		if n, ok := m["round"].(float64); ok && n >= 1 && n <= MaxRounds+1 && n == float64(int(n)) {
			steps[i].Round = &n
		}
		if v, ok := m["verdict"].(string); ok && (v == "pass" || v == "fail") && KindOf(steps, i) == protocol.RoleKindVerify {
			steps[i].Verdict = &v
		}
		if a, ok := m["approved"].(bool); ok && a && request.Mode == "stages" {
			steps[i].Approved = &a
		}
		if a, ok := m["again"].(bool); ok && a && request.Mode == "stages" && steps[i].Worker != nil {
			steps[i].Again = &a
		}
	}
	run := &protocol.ProjectRun{Mode: request.Mode, Goal: request.Goal, Roles: steps, Id: id, By: by, Status: status, Workflow: request.Workflow, Rounds: request.Rounds, Budget: request.Budget}
	loadSwarm(run, s.Run)
	if w, ok := s.Run["waiting"].(string); ok && staged(run) && status == "running" && stageNamed(stagesOf(steps), w) >= 0 {
		run.Waiting = &w
	}
	if f, ok := s.Run["failed"].(bool); ok && f && status == "done" {
		run.Failed = &f
	}
	// If a hire was interrupted, the owner can retry it.
	_, hadError := s.Run["error"].(string)
	if status == "running" && run.Waiting == nil && (hadError || !slices.ContainsFunc(steps, func(r protocol.ProjectStep) bool { return r.Worker != nil && r.Report == nil })) {
		why := "The office restarted before the next hire. Retry to continue."
		run.Error = &why
	}
	return run, owner, s.Board, s.Guidance
}

func clone(r protocol.ProjectRun) protocol.ProjectRun {
	r.Roles = slices.Clone(r.Roles)
	for i, s := range r.Roles {
		if s.Worker != nil {
			w := *s.Worker
			r.Roles[i].Worker = &w
		}
	}
	r.Forks = slices.Clone(r.Forks)
	return r
}

// BoardNote is what a team's or swarm's worker is told of its board, after its brief.
const BoardNote = "\n\nYour team shares a board (the office-board MCP tools, or the office-board command). `office-board read` shows what's new on it (who joined, " +
	"each handoff as it comes in, and notes). `office-board post <<'EOF'` … `EOF` posts a short note: " +
	"@Name wakes a teammate, @all everyone. `office-board wait` waits until someone mentions you, " +
	"without using tokens. `office-board swarm` shows where the run stands, and `office-board fork` hands a side task " +
	"to a helper of your own. Keep posts short; your handoff with office-project is posted there for you." + NarratorNote

// boardBrief is the office's first post on a run's board.
func boardBrief(run *protocol.ProjectRun) string {
	var roles []string
	for _, r := range run.Roles {
		roles = append(roles, r.Role)
	}
	return cutBytes(string(run.Mode)+" by "+run.By+" · "+strings.Join(roles, ", ")+"\n\n"+run.Goal, board.MaxPost)
}

// Board is the board of the latest run, with worker's name on it, if worker has a part in it.
func (p *Project) Board(worker string) (*board.Board, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil || p.board == nil {
		return nil, ""
	}
	if i, fi := memberOf(p.run, worker); i >= 0 {
		return p.board, p.run.Roles[i].Worker.Name
	} else if fi >= 0 {
		return p.board, p.run.Forks[fi].Worker.Name
	}
	return nil, ""
}

// cutBytes is s cut to at most n bytes, at a character's start.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// room is how many more workers the project can hire: free desks, as far as the worker limit goes.
func (p *Project) room() int {
	n := p.o.Workers.FreeSeats()
	if p.o.Room != nil {
		n = max(0, min(n, p.o.Room()))
	}
	return n
}
