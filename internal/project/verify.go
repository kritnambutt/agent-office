package project

// The verifier loop: when every verifier has handed off and one says FAIL, the work goes back to
// whoever did it last (the lead, or the builders), with what failed, and then back to the
// verifiers to check again, up to the run's rounds. A worker that has left is hired again with
// the same news after its brief.

import (
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func (p *Project) rounds(run *protocol.ProjectRun) int {
	if run.Rounds != nil {
		return int(*run.Rounds)
	}
	return DefaultRounds
}

func roundOf(s protocol.ProjectStep) int {
	if s.Round == nil {
		return 0
	}
	return int(*s.Round)
}

// checked is a verifier's handoff landing; p.mu is held.
func (p *Project) checked(run *protocol.ProjectRun) {
	verifiers := indexes(run.Roles, protocol.RoleKindVerify)
	var failed []string
	for _, i := range verifiers {
		v := run.Roles[i]
		if v.Report == nil {
			return
		}
		if v.Verdict != nil && *v.Verdict == "fail" {
			failed = append(failed, v.Role+" says\n"+*v.Report)
		}
	}
	if len(failed) == 0 {
		return
	}
	fix := fixers(run.Roles)
	round := 0
	for _, i := range fix {
		round = max(round, roundOf(run.Roles[i]))
	}
	if round >= p.rounds(run) {
		run.Status = "done"
		f := true
		run.Failed = &f
		p.toast("Checks still failing after "+strconv.Itoa(round)+" rounds · J to review", "warn")
		return
	}
	n := float64(round + 1)
	news := "The checks failed (round " + strconv.Itoa(round+1) + " of " + strconv.Itoa(p.rounds(run)) + ").\n\n" + strings.Join(failed, "\n\n") +
		"\n\nFix what failed, run the checks again and hand off again with office-project."
	for _, i := range verifiers {
		run.Roles[i].Report = nil
		run.Roles[i].Round = &n
	}
	for _, i := range fix {
		s := &run.Roles[i]
		s.Report, s.Round = nil, &n
		p.send(run, i, news)
	}
	if p.board != nil {
		_, _ = p.board.Post("office", "", "The checks failed: back to "+names(run, fix)+" (round "+strconv.Itoa(round+1)+").")
	}
	p.toast("Checks failed · back to "+names(run, fix), "warn")
}

// recheck is a fixer handing off again: once all have, the verifiers look again; p.mu is held.
func (p *Project) recheck(run *protocol.ProjectRun) {
	var handed []string
	for _, i := range fixers(run.Roles) {
		s := run.Roles[i]
		if s.Report == nil {
			return
		}
		handed = append(handed, s.Role+" handed off again\n"+*s.Report)
	}
	news := strings.Join(handed, "\n\n") + "\n\nCheck the work again as before, then hand off PASS or FAIL with office-project."
	for _, i := range indexes(run.Roles, protocol.RoleKindVerify) {
		if s := run.Roles[i]; s.Report == nil && roundOf(s) > 0 {
			p.send(run, i, news)
		}
	}
}

// send gives role i news: to its worker if it's still at work, or after its brief when it's hired
// again; p.mu is held.
func (p *Project) send(run *protocol.ProjectRun, i int, news string) {
	s := &run.Roles[i]
	if s.Worker != nil && p.o.Workers.Prompt(s.Worker.Id, news, run.By) == "" {
		return
	}
	s.Worker = nil
	if p.notes == nil {
		p.notes = map[int]string{}
	}
	p.notes[i] = news
}

func names(run *protocol.ProjectRun, ix []int) string {
	var out []string
	for _, i := range ix {
		out = append(out, run.Roles[i].Role)
	}
	return strings.Join(out, ", ")
}
