package project

// Forks: a team's or swarm's member hands a side task to a helper of its own with the board's fork
// tool. The office hires the helper at a free desk with the member's agent, in a worktree of its
// own; its handoff (office-project, as anyone's) goes on the board with an @mention of the member
// who forked it, and never moves the run on. The swarm tool's status is here too.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/board"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/workers"
)

const (
	// MaxForks is how many forks one member may have going at once, and MaxRunForks how many a run
	// may hire in all.
	MaxForks    = 2
	MaxRunForks = 8
	// ForkReportLimit is the most a fork's handoff may say, in characters.
	ForkReportLimit = 3000
)

// memberOf is the role worker plays in run (-1 for none), and its fork (-1 for none).
func memberOf(run *protocol.ProjectRun, worker string) (role, fork int) {
	role = slices.IndexFunc(run.Roles, func(r protocol.ProjectStep) bool { return r.Worker != nil && r.Worker.Id == worker })
	fork = slices.IndexFunc(run.Forks, func(f protocol.ProjectFork) bool { return f.Worker.Id == worker })
	return role, fork
}

// Controls says whether worker may post a control post on its run's board: the planner and the
// lead steer the team.
func (p *Project) Controls(worker string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil || p.board == nil {
		return false
	}
	i, _ := memberOf(p.run, worker)
	if i < 0 {
		return false
	}
	k := KindOf(p.run.Roles, i)
	return k == protocol.RoleKindPlan || k == protocol.RoleKindLead
}

// ForkBrief is what a fork is told: its task, and how it hands back.
func ForkBrief(run *protocol.ProjectRun, by, role, task string, git bool) string {
	parts := []string{
		"You are a helper " + by + " (" + role + ") hired for one side task, on a " + string(run.Mode) + " project for:\n" + run.Goal,
		"Your task\n" + task,
		by + " keeps working while you do this, and nobody else is doing it. Do only this task: don't take on the rest of the project.",
	}
	if git {
		parts = append(parts, "You work in a worktree of your own. Commit your work there, and name your branch in your handoff so "+by+" can take it.")
	}
	parts = append(parts, "When done, you MUST run the following shell command once to hand off what you did and found (up to "+strconv.Itoa(ForkReportLimit)+
		" characters). It is posted on the board for "+by+". A chat reply alone does not reach them.\n"+
		"office-project <<'OFFICE_REPORT'\nYour handoff here\nOFFICE_REPORT")
	return strings.Join(parts, "\n\n")
}

// Fork hires a helper for worker's side task. It returns the helper's name, or why not.
func (p *Project) Fork(worker, task string) (string, string) {
	// Asked before taking the lock: the office takes its own lock first.
	open := p.o.Open == nil || p.o.Open()
	p.mu.Lock()
	defer p.mu.Unlock()
	run := p.run
	if run == nil || run.Status != "running" || p.board == nil {
		return "", "No team or swarm is running here."
	}
	i, fi := memberOf(run, worker)
	if fi >= 0 {
		return "", "A helper can't fork: hand off what you have, and say what else needs doing."
	}
	if i < 0 {
		return "", "This worker has no part in the project."
	}
	step := run.Roles[i]
	if step.Report != nil {
		return "", "You've handed off already."
	}
	task = jsTrim(task)
	if task == "" || len(task) > board.MaxForkTask || strings.ContainsRune(task, 0) {
		return "", fmt.Sprintf("Give the fork a task of 1 to %d bytes.", board.MaxForkTask)
	}
	going := 0
	for _, f := range run.Forks {
		if f.By == step.Worker.Name && f.Report == nil {
			going++
		}
	}
	if going >= MaxForks {
		return "", fmt.Sprintf("You have %d helpers going already: wait for one to hand off.", going)
	}
	if len(run.Forks) >= MaxRunForks {
		return "", fmt.Sprintf("This run has hired its %d helpers.", MaxRunForks)
	}
	if err := p.hireFork(run, i, task, open); err != nil {
		return "", err.Error()
	}
	f := run.Forks[len(run.Forks)-1]
	p.publish()
	return f.Worker.Name, ""
}

// hireFork hires the helper and puts it on the board; p.mu is held.
func (p *Project) hireFork(run *protocol.ProjectRun, i int, task string, open bool) error {
	if !open {
		return errors.New("The floor is closed.")
	}
	if p.o.Active != nil && !p.o.Active(p.owner) {
		return errors.New("The hiring account is no longer active.")
	}
	if stopped, _ := p.checkBudget(run); stopped {
		return errors.New("The run's budget is spent.")
	}
	if why := p.paused(); why != "" {
		return errors.New(why)
	}
	r := run.Roles[i]
	if !slices.Contains(p.Installed(), r.Provider) {
		return errors.New(string(r.Provider) + " is no longer installed.")
	}
	seat, ok := p.o.Workers.FreeSeat()
	if !ok || p.room() < 1 {
		return errors.New("No free desk for a helper.")
	}
	by := r.Worker.Name
	prompt := ForkBrief(run, by, r.Role, task, p.o.Git) + BoardNote
	h := workers.Hire{DeskID: seat.ID, By: run.By, Prompt: prompt, Kind: "agent", Provider: string(r.Provider), Model: r.Model, Worktree: p.o.Git, Owner: p.owner}
	if r.Effort != nil {
		h.Effort = *r.Effort
	}
	w, err := p.o.Workers.Spawn(h)
	if err != "" {
		return errors.New(err)
	}
	f := protocol.ProjectFork{By: by, Role: r.Role, Task: task, Worker: protocol.ProjectForkWorker{Id: w.Id, Name: w.Name}}
	if w.Worktree != nil {
		branch := w.Worktree.Branch
		f.Worker.Branch = &branch
		_ = keepBriefing(w.Worktree.Path, prompt)
	}
	run.Forks = append(run.Forks, f)
	p.board.Join(w.Name, "Helper of "+by, deref(r.Model), cutBytes(task, 200))
	_, _ = p.board.Post("office", "", w.Name+" joined as "+by+"'s helper: "+cutBytes(task, 300))
	p.toast("Project · "+w.Name+" helps "+by, "info")
	return nil
}

// forkReport takes a helper's handoff: it goes on the board for whoever forked it; p.mu is held.
func (p *Project) forkReport(run *protocol.ProjectRun, fi int, text string) string {
	f := &run.Forks[fi]
	if f.Report != nil {
		return "Already handed off."
	}
	if jsTrim(text) == "" || units(text) > ForkReportLimit || strings.ContainsRune(text, 0) {
		return "Send a handoff of 1 to " + strconv.Itoa(ForkReportLimit) + " characters."
	}
	report := jsTrim(text)
	f.Report = &report
	if w, ok := p.o.Workers.Get(f.Worker.Id); ok && w.Worktree != nil && w.Worktree.Branch != "" {
		branch := w.Worktree.Branch
		f.Worker.Branch = &branch
	}
	if p.board != nil {
		_, _ = p.board.Post(f.Worker.Name, "handoff", cutBytes("@"+f.By+" "+report, board.MaxPost))
		p.board.Leave(f.Worker.Name)
	}
	p.publish()
	return ""
}

// Status is where worker's run stands, for the board's swarm tool, if worker has a part in it.
func (p *Project) Status(worker string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	run := p.run
	if run == nil {
		return "", false
	}
	if i, fi := memberOf(run, worker); i < 0 && fi < 0 {
		return "", false
	}
	return StatusText(run), true
}

// StatusText is a run as the swarm tool reads it.
func StatusText(run *protocol.ProjectRun) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s\nGoal: %s\n", run.Mode, run.Status, run.Goal)
	if run.Error != nil {
		fmt.Fprintf(&b, "Note: %s\n", *run.Error)
	}
	if run.Budget != nil {
		spent := 0.0
		if run.Spent != nil {
			spent = *run.Spent
		}
		fmt.Fprintf(&b, "Budget: $%.2f, $%.2f spent\n", *run.Budget, spent)
	}
	if run.Plan != nil {
		fmt.Fprintf(&b, "Plan: %s\nDone when:\n", run.Plan.Summary)
		for _, c := range run.Plan.Criteria {
			fmt.Fprintf(&b, "- %s\n", c)
		}
	}
	b.WriteString("Parts:\n")
	for i, r := range run.Roles {
		fmt.Fprintf(&b, "- %s (%s): ", r.Role, StageOf(run.Roles, i))
		switch {
		case r.Worker == nil:
			b.WriteString("not hired yet")
		case r.Report != nil:
			b.WriteString(r.Worker.Name + ", handed off")
			if r.Verdict != nil {
				b.WriteString(" (" + strings.ToUpper(string(*r.Verdict)) + ")")
			}
		default:
			b.WriteString(r.Worker.Name)
			if r.Lane != nil {
				b.WriteString(", " + string(*r.Lane))
			}
		}
		if a, ok := assignmentOf(run, r.Role); ok {
			b.WriteString("; " + cutBytes(a.Task, 160))
		}
		b.WriteString("\n")
	}
	if len(run.Forks) > 0 {
		b.WriteString("Helpers:\n")
		for _, f := range run.Forks {
			state := "working"
			if f.Report != nil {
				state = "handed off"
			}
			fmt.Fprintf(&b, "- %s for %s, %s: %s\n", f.Worker.Name, f.By, state, cutBytes(f.Task, 160))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// loadSwarm takes back what project-command.json kept of a run's plan, spending and helpers,
// checked as they were when they came in; whatever doesn't check out is left out.
func loadSwarm(run *protocol.ProjectRun, raw map[string]any) {
	if plan, ok := raw["plan"].(map[string]any); ok && swarmPlans(run) {
		data, _ := json.Marshal(plan)
		if p, why := ParsePlan(string(data), builderNames(run.Roles)); why == "" {
			run.Plan = &p
		}
	}
	if n, ok := raw["spent"].(float64); ok && n >= 0 && run.Budget != nil {
		run.Spent = &n
	}
	list, _ := raw["forks"].([]any)
	for _, item := range list {
		if len(run.Forks) >= MaxRunForks {
			break
		}
		m, _ := item.(map[string]any)
		w, _ := m["worker"].(map[string]any)
		by, ok1 := m["by"].(string)
		role, ok2 := m["role"].(string)
		task, ok3 := m["task"].(string)
		id, ok4 := w["id"].(string)
		name, ok5 := w["name"].(string)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || id == "" || name == "" || task == "" || len(task) > board.MaxForkTask {
			continue
		}
		f := protocol.ProjectFork{By: by, Role: role, Task: task, Worker: protocol.ProjectForkWorker{Id: id, Name: name}}
		if b, ok := w["branch"].(string); ok {
			f.Worker.Branch = &b
		}
		if rep, ok := m["report"].(string); ok {
			if jsTrim(rep) == "" || units(rep) > ForkReportLimit {
				continue
			}
			f.Report = &rep
		}
		run.Forks = append(run.Forks, f)
	}
}
