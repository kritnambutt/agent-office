package project

// A stages run: the roles go one stage after another, in the order they're listed (a workflow
// like grill me → spec → plan → check the plan → build → check → review → enhance). Roles next
// to each other with the same stage work at the same time. A verify stage checks the stage of work
// before it: a FAIL sends that stage back with what failed, up to the run's rounds, as a team's
// verifier does. Each stage starts from the branches of the one before, so the work carries on,
// and reads what every earlier stage handed off. A role that asks talks with the person in its
// terminal before it hands off; a stage that needs approval waits, once it has handed off, for
// the person to approve it or send it back with notes (Approve). No board: one stage at a time
// has no one to talk to.

import (
	"slices"
	"strconv"
	"strings"

	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/workflow"
)

// NotesLimit is how long the person's notes on sending a stage back can be.
const NotesLimit = 2000

func staged(run *protocol.ProjectRun) bool { return run.Mode == "stages" }

type stage struct {
	name  string
	roles []int
	check bool
}

// stagesOf is a roster's stages, in order.
func stagesOf(roles []protocol.ProjectStep) []stage {
	var out []stage
	for i, r := range roles {
		name := workflow.StageName(r.Role, r.Stage)
		if n := len(out); n > 0 && strings.EqualFold(out[n-1].name, name) {
			out[n-1].roles = append(out[n-1].roles, i)
			continue
		}
		out = append(out, stage{name: name, roles: []int{i}, check: KindOf(roles, i) == protocol.RoleKindVerify})
	}
	return out
}

// stageAt is which of stages role i is in.
func stageAt(stages []stage, i int) int {
	return slices.IndexFunc(stages, func(s stage) bool { return slices.Contains(s.roles, i) })
}

// stageNamed is the stage called name, if any.
func stageNamed(stages []stage, name string) int {
	return slices.IndexFunc(stages, func(s stage) bool { return s.name == name })
}

// workBefore is the stage of work before stage si: the one a check at si looks at and sends back.
func workBefore(stages []stage, si int) int {
	for j := si - 1; j >= 0; j-- {
		if !stages[j].check {
			return j
		}
	}
	return -1
}

func handedOff(roles []protocol.ProjectStep, s stage) bool {
	return !slices.ContainsFunc(s.roles, func(i int) bool { return roles[i].Report == nil })
}

func needsApproval(roles []protocol.ProjectStep, s stage) bool {
	return slices.ContainsFunc(s.roles, func(i int) bool { return roles[i].Approve != nil && *roles[i].Approve })
}

func approved(roles []protocol.ProjectStep, s stage) bool {
	return !slices.ContainsFunc(s.roles, func(i int) bool { return roles[i].Approved == nil || !*roles[i].Approved })
}

// nextStage is the roles of the first stage with work left, unless the run waits for the person.
func nextStage(run *protocol.ProjectRun) []int {
	if run.Waiting != nil {
		return nil
	}
	for _, s := range stagesOf(run.Roles) {
		var open []int
		for _, i := range s.roles {
			if run.Roles[i].Report == nil {
				open = append(open, i)
			}
		}
		if len(open) > 0 {
			return open
		}
	}
	return nil
}

// biggestStage is how many workers a stages run has at once at most.
func biggestStage(roles []protocol.ProjectRole) int {
	steps := make([]protocol.ProjectStep, len(roles))
	for i, r := range roles {
		steps[i] = protocol.ProjectStep{Role: r.Role, Stage: r.Stage, Kind: r.Kind}
	}
	n := 0
	for _, s := range stagesOf(steps) {
		n = max(n, len(s.roles))
	}
	return n
}

// checkStagesRoster says what's wrong with a stages roster from a request, if anything.
func checkStagesRoster(roles []protocol.ProjectRole) string {
	parts := make([]workflow.StagePart, len(roles))
	for i, r := range roles {
		if r.Kind == nil {
			return "Give every role of a stages run a part: plan, build, lead or verify."
		}
		parts[i] = workflow.StagePart{Role: r.Role, Stage: r.Stage, Kind: *r.Kind, Approve: r.Approve != nil && *r.Approve, Back: r.Back}
	}
	return workflow.CheckStages(parts)
}

// stageHandedOff is role i's handoff landing in a stages run: a check stage that has all its
// verdicts may send the work back, a stage of work handed off again goes back to its checkers, and
// a stage that needs the person's OK waits for it; p.mu is held.
func (p *Project) stageHandedOff(run *protocol.ProjectRun, i int) {
	stages := stagesOf(run.Roles)
	si := stageAt(stages, i)
	s := stages[si]
	if !handedOff(run.Roles, s) {
		return
	}
	if s.check {
		p.stageChecked(run, stages, si)
	}
	if run.Status == "running" && handedOff(run.Roles, s) && needsApproval(run.Roles, s) && !approved(run.Roles, s) {
		name := s.name
		run.Waiting = &name
		if p.board != nil {
			_, _ = p.board.Post("office", "", s.name+" waits for "+run.By+" to approve it.")
		}
		p.toast(s.name+" is ready for you: approve it or send it back with notes.", "info")
	}
}

// backTo is the stage a NO at stage si goes back to: the one its roles name, or else the stage of
// work before a check, or the stage itself for an approval.
func backTo(roles []protocol.ProjectStep, stages []stage, si int) int {
	to := -1
	for _, i := range stages[si].roles {
		if b := roles[i].Back; b != nil {
			if j := slices.IndexFunc(stages, func(s stage) bool { return strings.EqualFold(s.name, strings.TrimSpace(*b)) }); j >= 0 && j <= si && (to < 0 || j < to) {
				to = j
			}
		}
	}
	switch {
	case to >= 0:
		return to
	case stages[si].check:
		return workBefore(stages, si)
	}
	return si
}

// sendBack sends the run back from stage si to stage to with news: to's roles are told why and do
// their part again, and every stage after it up to si does its part again when its turn comes;
// p.mu is held.
func (p *Project) sendBack(run *protocol.ProjectRun, stages []stage, si, to int, news string) {
	n := 0
	for _, i := range stages[to].roles {
		n = max(n, roundOf(run.Roles[i])+1)
	}
	round := float64(n)
	for j := to; j <= si; j++ {
		for _, i := range stages[j].roles {
			r := &run.Roles[i]
			r.Report, r.Verdict, r.Approved, r.Again = nil, nil, nil, nil
			if j == to {
				r.Round = &round
				p.send(run, i, news)
			} else if r.Worker != nil {
				t := true
				r.Again = &t
			}
		}
	}
	if si > to {
		for _, i := range stages[si].roles {
			run.Roles[i].Round = &round
		}
	}
}

// stageChecked is check stage si with every verdict in: on a FAIL, the run goes back to the stage
// it names (the stage of work before it unless it says otherwise), up to the run's rounds; p.mu is held.
func (p *Project) stageChecked(run *protocol.ProjectRun, stages []stage, si int) {
	var failed []string
	for _, i := range stages[si].roles {
		if v := run.Roles[i]; v.Verdict != nil && *v.Verdict == "fail" {
			failed = append(failed, v.Role+" says\n"+*v.Report)
		}
	}
	to := backTo(run.Roles, stages, si)
	if len(failed) == 0 || to < 0 {
		return
	}
	round := 0
	for _, i := range stages[to].roles {
		round = max(round, roundOf(run.Roles[i]))
	}
	if round >= p.rounds(run) {
		run.Status = "done"
		f := true
		run.Failed = &f
		p.toast(stages[si].name+" still fails after "+strconv.Itoa(round)+" rounds · J to review", "warn")
		return
	}
	news := stages[si].name + " sent the work back to you (round " + strconv.Itoa(round+1) + " of " + strconv.Itoa(p.rounds(run)) + ").\n\n" + strings.Join(failed, "\n\n") +
		"\n\nFix what failed, check it again and hand off again with office-project."
	p.sendBack(run, stages, si, to, news)
	p.toast(stages[si].name+" failed · back to "+stages[to].name, "warn")
}

// againNote is what a role told to do its part again hears when its turn comes: what the stage
// before it handed off this time.
func againNote(run *protocol.ProjectRun, i int) string {
	stages := stagesOf(run.Roles)
	si := stageAt(stages, i)
	var handed []string
	if wi := workBefore(stages, si); wi >= 0 {
		for _, j := range stages[wi].roles {
			if r := run.Roles[j]; r.Report != nil {
				handed = append(handed, r.Role+" ("+stages[wi].name+") handed off again\n"+*r.Report)
			}
		}
	}
	do := "Do your part again from there and hand off again with office-project."
	if stages[si].check {
		do = "Check the work again as before, then hand off PASS or FAIL with office-project."
	}
	return "An earlier stage was sent back and done again, so your part runs again.\n\n" + strings.Join(handed, "\n\n") + "\n\n" + do
}

// prompts tells the roles in todo that do their part again, now that it's their turn; p.mu is held.
func (p *Project) prompts(run *protocol.ProjectRun, todo []int) {
	for _, i := range todo {
		if r := &run.Roles[i]; r.Again != nil && r.Worker != nil {
			r.Again = nil
			p.send(run, i, againNote(run, i))
		}
	}
}

// Approve is the person's answer to the stage waiting on them: with no notes it goes on, with
// notes the stage is sent back to do again. It returns what's wrong, if anything.
func (p *Project) Approve(name, notes string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	run := p.run
	if run == nil || run.Status != "running" || !staged(run) {
		return "No active project here."
	}
	if run.Waiting == nil || *run.Waiting != name {
		return "That stage isn't waiting for you."
	}
	stages := stagesOf(run.Roles)
	si := stageNamed(stages, name)
	s := stages[si]
	notes = jsTrim(notes)
	if units(notes) > NotesLimit || strings.ContainsRune(notes, 0) {
		return "Keep your notes to " + strconv.Itoa(NotesLimit) + " characters."
	}
	run.Waiting = nil
	if notes == "" {
		t := true
		for _, i := range s.roles {
			run.Roles[i].Approved = &t
		}
		p.toast(name+" approved.", "info")
	} else {
		to := backTo(run.Roles, stages, si)
		news := run.By + " read the handoff of " + name + " and sent it back to you:\n\n" + notes + "\n\nChange what they asked for and hand off again with office-project."
		p.sendBack(run, stages, si, to, news)
		p.toast(name+" sent back to "+stages[to].name+" with your notes.", "info")
	}
	p.publish()
	p.kick()
	return ""
}

// stageBrief is what the worker in role index of a stages run is told: the stages, where it is
// among them, what the earlier ones handed off, and its own part.
func stageBrief(run *protocol.ProjectRun, index int, git bool) string {
	roles := run.Roles
	role := roles[index]
	stages := stagesOf(roles)
	si := stageAt(stages, index)
	here := stages[si]
	focus := role.Focus
	if focus == "" {
		focus = role.Role
	}
	parts := []string{
		role.Role + " · " + run.Goal,
		"Your focus is " + focus + " Follow the project instructions. Reply in the language of the goal.",
		"Hive Deck manages all hiring and handoffs. Do not hire other workers, send them home or delegate outside this roster.",
	}
	var plan []string
	for j, s := range stages {
		var who []string
		for _, i := range s.roles {
			who = append(who, roles[i].Role)
		}
		line := strconv.Itoa(j+1) + ". " + s.name + ": " + strings.Join(who, ", ")
		back := ""
		usual := j
		if s.check {
			usual = workBefore(stages, j)
		}
		if to := backTo(roles, stages, j); to >= 0 && to != usual {
			back = "; NO goes back to " + stages[to].name
		}
		if s.check {
			line += " (checks " + stages[max(0, workBefore(stages, j))].name + back + ")"
		}
		if needsApproval(roles, s) {
			line += " (the person approves it" + back + ")"
		}
		if j == si {
			line += "  ← you are here"
		}
		plan = append(plan, line)
	}
	parts = append(parts, "This project runs in stages, one after another:\n"+strings.Join(plan, "\n"))
	if len(here.roles) > 1 {
		var others []string
		for _, i := range here.roles {
			if i != index {
				others = append(others, "- "+roles[i].Role+" — "+roles[i].Focus)
			}
		}
		parts = append(parts, "Working on this stage at the same time as you (keep to your own part):\n"+strings.Join(others, "\n"))
	}
	branchOf := func(r protocol.ProjectStep) string {
		if r.Worker != nil && r.Worker.Branch != nil {
			return *r.Worker.Branch
		}
		return "shared folder"
	}
	var earlier []string
	for _, s := range stages[:si] {
		for _, i := range s.roles {
			earlier = append(earlier, s.name+" · "+roles[i].Role+" ("+branchOf(roles[i])+")\n"+orUndefined(roles[i].Report))
		}
	}
	if len(earlier) > 0 {
		parts = append(parts, "What the earlier stages handed off\n\n"+strings.Join(earlier, "\n\n"))
	}
	wi := workBefore(stages, si)
	var from []string
	if wi >= 0 {
		for _, i := range stages[wi].roles {
			if b := branchOf(roles[i]); b != "shared folder" {
				from = append(from, b)
			}
		}
	}
	if here.check {
		where := ""
		if git && len(from) > 0 {
			where = "Inspect " + strings.Join(from, " and ") + " without committing to them. "
		}
		parts = append(parts, "Check the work of "+stages[wi].name+" against the goal and what the earlier stages agreed: read it, run the checks and try the result. Do not fix anything or edit files. "+where+
			"Hand off with PASS or FAIL alone on the first line, then the evidence. On FAIL, list each problem, how to see it and what done looks like, so it can be fixed.")
	} else {
		if git && len(from) > 0 {
			parts = append(parts, "Start from the work so far: merge "+strings.Join(from, " and ")+" into your worktree (git merge) before you change anything. Leave the other branches and the main checkout intact.")
		} else if wi >= 0 {
			parts = append(parts, "This folder is shared with the earlier stages: what they made is already here.")
		}
		if role.Ask != nil && *role.Ask {
			parts = append(parts, "The person who started this project is watching your terminal and answers you there. Before anything else, interview them: ask one question at a time, wait for the answer, dig into anything vague, and keep going until you both agree there's enough. Then sum up what you agreed, ask them to confirm it, and only then hand off.")
		}
		keep := "Keep what you make in files in the project (a document under docs/, the plan, the assets themselves), so the later stages can open them"
		if git {
			keep += ", and commit them on your branch"
		}
		parts = append(parts, "Do this stage's part and only that: the later stages do theirs. "+keep+". Your handoff says what you made, where it is, and what the next stage should know.")
		var checks []string
		for j := si + 1; j < len(stages) && stages[j].check; j++ {
			checks = append(checks, stages[j].name)
		}
		if len(checks) > 0 {
			parts = append(parts, "After you hand off, "+strings.Join(checks, " and ")+" will check your work and may send it back to you with what failed. Fix it, check again and hand off again.")
		}
	}
	if needsApproval(roles, here) {
		parts = append(parts, "After you hand off, the person reads your handoff and approves it or sends it back with notes. Make it easy to review: what you made, where to look, and anything you want them to decide.")
	}
	what, limit := "report", limitOf(roles, index)
	if here.check {
		what = "verdict"
	} else if limit == PlanLimit {
		what = "plan"
	}
	return strings.Join(append(parts, handoffNote(run, git, what, limit)), "\n\n")
}
