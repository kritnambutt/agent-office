package workflow

// Choose: which workflow fits a goal, and whether one worker should carry it all (so no context
// is lost between hands) or a swarm should split it (because it comes apart into pieces that
// don't need each other). The words of the goal decide; Draft asks a small model instead.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kritnambutt/hive-deck/internal/protocol"
)

// MaxBuilders is how many builders a swarm the office suggests can have (the project's limit).
const MaxBuilders = 8

// carryWords say the job is one thread of thought that shouldn't change hands.
var carryWords = []string{
	"refactor", "migrate", "debug", "root cause", "step by step", "one file", "single file", "keep context", "continue", "carry on",
	"ต่อเนื่อง", "ทีละขั้น", "ไฟล์เดียว", "ต่อจาก", "ทำต่อ", "รีแฟคเตอร์", "หาสาเหตุ",
}

// splitWords say the job comes apart into separate pieces.
var splitWords = []string{"in parallel", "separately", "each", "multiple", "several", "แยกกัน", "พร้อมกัน", "หลาย", "แต่ละ"}

var (
	bullet    = regexp.MustCompile(`(?m)^\s*(?:[-*•]|\d+[.)])\s+\S`)
	separator = regexp.MustCompile(`(?i),|;|\s\+\s|\sand\s|\sและ\s|\sกับ\s|、`)
)

// Signals is what the words of a goal say about how to split it.
type Signals struct {
	// Parts is how many separate pieces it names.
	Parts int
	// Carry: it reads as one thread that one worker should keep.
	Carry bool
	// Split: it asks for pieces done apart.
	Split bool
	Short bool
}

// Read reads a goal's signals.
func Read(goal string) Signals {
	lower := strings.ToLower(goal)
	s := Signals{Short: utf8.RuneCountInString(strings.TrimSpace(goal)) <= 100}
	if n := len(bullet.FindAllString(goal, -1)); n >= 2 {
		s.Parts = n
	} else {
		s.Parts = len(separator.FindAllString(goal, -1)) + 1
	}
	s.Carry = slices.ContainsFunc(carryWords, func(w string) bool { return strings.Contains(lower, w) })
	s.Split = slices.ContainsFunc(splitWords, func(w string) bool { return strings.Contains(lower, w) })
	return s
}

// hits is which of w's keywords the goal has: a word in a script with spaces only as a whole
// word ("expo" isn't in "export"), one in a script without them (Thai) anywhere.
func hits(w protocol.Workflow, lower string) []string {
	var out []string
	for _, k := range w.Keywords {
		k := strings.ToLower(k)
		if k == "" {
			continue
		}
		if isLatin(k) {
			if regexp.MustCompile(`(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(k) + `($|[^\p{L}\p{N}])`).MatchString(lower) {
				out = append(out, k)
			}
		} else if strings.Contains(lower, k) {
			out = append(out, k)
		}
	}
	return out
}

func isLatin(s string) bool {
	for _, r := range s {
		if r > unicode.MaxLatin1 {
			return false
		}
	}
	return true
}

// Choose picks a workflow from list for goal, and how to staff it.
func Choose(goal string, list []protocol.Workflow) protocol.WorkflowPick {
	lower := strings.ToLower(goal)
	best, words := -1, []string(nil)
	for i, w := range list {
		if h := hits(w, lower); len(h) > len(words) {
			best, words = i, h
		}
	}
	var w protocol.Workflow
	if best >= 0 {
		w = list[best]
	} else if g, ok := Find(list, "general"); ok {
		w = g
	} else {
		w = Builtins()[0]
	}
	var why string
	if len(words) > 0 {
		why = "Matched " + w.Label + " (" + strings.Join(words, ", ") + ")."
	} else {
		why = "No saved workflow named this kind of job, so " + w.Label + "."
	}
	return staff(goal, w, best >= 0, why)
}

// Use staffs goal with the workflow w the person chose.
func Use(goal string, w protocol.Workflow) protocol.WorkflowPick {
	return staff(goal, w, true, "You chose "+w.Label+".")
}

// staff is how goal is staffed with w: matched says w fits the goal by name or by choice.
func staff(goal string, w protocol.Workflow, matched bool, first string) protocol.WorkflowPick {
	sig := Read(goal)
	mode := w.Shape
	why := []string{first}
	rounds := 2
	if w.Rounds != nil {
		rounds = int(*w.Rounds)
	}
	if mode == "stages" {
		var names []string
		for _, r := range w.Roles {
			if n := StageName(r.Role, r.Stage); len(names) == 0 || names[len(names)-1] != n {
				names = append(names, n)
			}
		}
		why = append(why, "It runs in "+strconv.Itoa(len(names))+" stages, one after another: "+strings.Join(names, " → ")+".")
		return protocol.WorkflowPick{Workflow: w.Name, Mode: mode, Roles: slices.Clone(w.Roles), Rounds: float64(rounds), Why: strings.Join(why, " ")}
	}
	switch {
	case mode == "solo":
		why = append(why, "One worker carries it from start to finish, so nothing is lost between hands.")
	case sig.Carry && !sig.Split:
		mode = "solo"
		why = append(why, "It reads as one continuous thread, so one worker carries it instead of splitting it.")
	case !matched && sig.Short && sig.Parts <= 1 && !sig.Split:
		mode = "solo"
		why = append(why, "It's small and in one piece, so one worker is enough.")
	case (sig.Parts >= 3 || sig.Split) && mode == "team":
		mode = "swarm"
		why = append(why, strconv.Itoa(sig.Parts)+" separate parts, so they're built in parallel.")
	case mode == "swarm":
		why = append(why, "It splits into parts that can be built in parallel.")
	}
	roles := Reshape(w.Roles, mode, sig.Parts)
	mode = Fit(mode, roles)
	if slices.ContainsFunc(roles, func(r protocol.WorkflowRole) bool { return r.Kind == protocol.RoleKindVerify }) {
		why = append(why, "A verifier checks the result and sends it back if it fails.")
	}
	return protocol.WorkflowPick{Workflow: w.Name, Mode: mode, Roles: roles, Rounds: float64(rounds), Why: strings.Join(why, " ")}
}

// Reshape fits a workflow's roles to mode: one doer for solo (with its verifiers), a planner,
// builders and a lead for a swarm, as many builders as there are parts.
func Reshape(roles []protocol.WorkflowRole, mode protocol.ProjectMode, parts int) []protocol.WorkflowRole {
	of := func(k protocol.RoleKind) []protocol.WorkflowRole {
		var out []protocol.WorkflowRole
		for _, r := range roles {
			if r.Kind == k {
				out = append(out, r)
			}
		}
		return out
	}
	plan, build, lead, verify := of(protocol.RoleKindPlan), of(protocol.RoleKindBuild), of(protocol.RoleKindLead), of(protocol.RoleKindVerify)
	switch mode {
	case "solo":
		if len(plan)+len(lead) == 0 && len(build) == 1 {
			return roles
		}
		doer := protocol.WorkflowRole{Role: "Developer", Kind: protocol.RoleKindBuild}
		switch {
		case len(build) == 1:
			doer.Role, doer.Prefer = build[0].Role, build[0].Prefer
		case len(lead) > 0:
			doer.Role, doer.Prefer = lead[0].Role, lead[0].Prefer
		case len(build) > 0:
			doer.Prefer = build[0].Prefer
		}
		doer.Focus = "Carry the whole goal yourself, from plan to checked result, so nothing is lost between hands."
		return append([]protocol.WorkflowRole{doer}, verify...)
	case "swarm":
		if len(plan) == 0 {
			plan = []protocol.WorkflowRole{{Role: "Planner", Focus: "Split the goal into parts that don't overlap, with acceptance tests.", Kind: protocol.RoleKindPlan, Prefer: []protocol.AgentProvider{"claude"}}}
		}
		if len(lead) == 0 {
			lead = []protocol.WorkflowRole{{Role: "Lead", Focus: "Integrate the parts and check them together.", Kind: protocol.RoleKindLead, Prefer: []protocol.AgentProvider{"claude", "codex"}}}
		}
		want := min(max(parts, len(build), 2), MaxBuilders)
		for n := 1; len(build) < want; n++ {
			name := "Builder " + string(rune('A'+len(build)))
			if slices.ContainsFunc(build, func(r protocol.WorkflowRole) bool { return r.Role == name }) {
				continue
			}
			prefer := []protocol.AgentProvider{"codex", "opencode", "gemini", "claude"}
			if len(build) > 0 {
				prefer = build[len(build)%max(1, len(build))].Prefer
			}
			build = append(build, protocol.WorkflowRole{Role: name, Focus: "Part " + strconv.Itoa(len(build)+1) + " of the plan.", Kind: protocol.RoleKindBuild, Prefer: prefer})
		}
		return slices.Concat(plan, build, lead, verify)
	}
	return roles
}

// Fit is the mode a roster of roles can run as: solo for one doer, a team for two or three, a
// swarm for more (or three that were meant to swarm). Stages stay stages.
func Fit(mode protocol.ProjectMode, roles []protocol.WorkflowRole) protocol.ProjectMode {
	if mode == "stages" {
		return mode
	}
	doers := 0
	for _, r := range roles {
		if r.Kind != protocol.RoleKindVerify {
			doers++
		}
	}
	switch {
	case doers <= 1:
		return "solo"
	case doers >= 4:
		return "swarm"
	case doers == 2 || mode == "solo":
		return "team"
	}
	return mode
}
