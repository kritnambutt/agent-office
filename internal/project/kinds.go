package project

// The parts a role can play in a run, and the order they go in: plan, build (together), lead,
// verify. A roster sent without kinds gets them from its shape, as it always had: the first role
// plans, the last leads and the ones between build; one role alone builds.

import (
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// phases is the order roles are hired in; each phase starts when the one before has handed off.
var phases = []protocol.RoleKind{protocol.RoleKindPlan, protocol.RoleKindBuild, protocol.RoleKindLead, protocol.RoleKindVerify}

// DefaultRounds is how many times verifiers can send work back when a request doesn't say.
const (
	DefaultRounds = 2
	MaxRounds     = 5
)

// kindAt is the part of role i of a roster of count roles, given what it was sent with.
func kindAt(given *protocol.RoleKind, count, i int) protocol.RoleKind {
	if given != nil {
		return *given
	}
	switch {
	case count == 1:
		return protocol.RoleKindBuild
	case i == 0:
		return protocol.RoleKindPlan
	case i == count-1:
		return protocol.RoleKindLead
	}
	return protocol.RoleKindBuild
}

// KindOf is the part role i plays in a run.
func KindOf(roles []protocol.ProjectStep, i int) protocol.RoleKind {
	return kindAt(roles[i].Kind, len(roles), i)
}

func phaseOf(k protocol.RoleKind) int { return slices.Index(phases, k) }

// indexes is which roles play kind k.
func indexes(roles []protocol.ProjectStep, k protocol.RoleKind) []int {
	var out []int
	for i := range roles {
		if KindOf(roles, i) == k {
			out = append(out, i)
		}
	}
	return out
}

// workers is how many roles do the job rather than check it.
func doers(roles []protocol.ProjectStep) int {
	return len(roles) - len(indexes(roles, protocol.RoleKindVerify))
}

// solo says whether one role carries the whole job (with or without someone checking it).
func solo(roles []protocol.ProjectStep) bool {
	return doers(roles) == 1 && len(indexes(roles, protocol.RoleKindBuild)) == 1
}

// StageOf is how a role's part reads: Solo, Plan, Build, Review or Verify.
func StageOf(roles []protocol.ProjectStep, i int) string {
	switch KindOf(roles, i) {
	case protocol.RoleKindPlan:
		return "Plan"
	case protocol.RoleKindLead:
		return "Review"
	case protocol.RoleKindVerify:
		return "Verify"
	}
	if solo(roles) {
		return "Solo"
	}
	return "Build"
}

// next is the roles of the first phase with work left, and that phase.
func next(roles []protocol.ProjectStep) ([]int, protocol.RoleKind) {
	for _, k := range phases {
		var open []int
		for _, i := range indexes(roles, k) {
			if roles[i].Report == nil {
				open = append(open, i)
			}
		}
		if len(open) > 0 {
			return open, k
		}
	}
	return nil, ""
}

// fixers are the roles a verifier's FAIL goes back to: the last phase that does the work.
func fixers(roles []protocol.ProjectStep) []int {
	for _, k := range []protocol.RoleKind{protocol.RoleKindLead, protocol.RoleKindBuild, protocol.RoleKindPlan} {
		if ix := indexes(roles, k); len(ix) > 0 {
			return ix
		}
	}
	return nil
}

// verdictOf reads a verifier's handoff: PASS or FAIL on its first line.
func verdictOf(report string) string {
	first := strings.ToUpper(strings.TrimLeft(jsTrim(report), "*#>- "))
	switch {
	case strings.HasPrefix(first, "PASS"):
		return "pass"
	case strings.HasPrefix(first, "FAIL"):
		return "fail"
	}
	return ""
}

// checkKinds says what's wrong with the kinds a roster was sent with, if anything: all or none,
// in phase order, and someone to do the work.
func checkKinds(roles []protocol.ProjectRole) string {
	given := 0
	for _, r := range roles {
		if r.Kind != nil {
			given++
		}
	}
	if given == 0 {
		return ""
	}
	if given != len(roles) {
		return "Give every role a part, or none."
	}
	last, doing := -1, 0
	for _, r := range roles {
		p := phaseOf(*r.Kind)
		if p < 0 {
			return "Choose plan, build, lead or verify for each role."
		}
		if p < last {
			return "Put the roles in order: plan, build, lead, then verify."
		}
		last = p
		if *r.Kind != protocol.RoleKindVerify {
			doing++
		}
	}
	if doing == 0 {
		return "Someone has to do the work, not only check it."
	}
	return ""
}
