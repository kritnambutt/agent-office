package project

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/providers"
	"github.com/kritnambutt/hive-deck/internal/shared"
	"github.com/kritnambutt/hive-deck/internal/workflow"
)

// The limits in src/shared/project.ts.
const (
	MaxBuilders = 8
	// MaxVerifiers is how many verifiers a run can have.
	MaxVerifiers = 2
	GoalLimit    = 5000
	PlanLimit    = 4000
	ReportLimit  = 2000
)

func limitOf(roles []protocol.ProjectStep, i int) int {
	if KindOf(roles, i) == protocol.RoleKindPlan {
		return PlanLimit
	}
	return ReportLimit
}

// sizeOK says whether a roster of roles fits mode: one doer for solo, two or three for a team,
// three up to MaxBuilders+2 for a swarm, and at most MaxVerifiers checking any of them.
func sizeOK(mode string, roles []protocol.ProjectRole) bool {
	steps := make([]protocol.ProjectStep, len(roles))
	for i, r := range roles {
		steps[i] = protocol.ProjectStep{Kind: r.Kind}
	}
	if len(indexes(steps, protocol.RoleKindVerify)) > MaxVerifiers && mode != "stages" {
		return false
	}
	n := doers(steps)
	if mode == "stages" {
		return n >= 1
	}
	return mode == "solo" && n == 1 || mode == "team" && n >= 2 && n <= 3 || mode == "swarm" && n >= 3 && n <= MaxBuilders+2
}

// Read checks a request to start a project, as the browser sent it (decoded JSON), against the
// installed CLIs. A worker, a branch, a report or a stage is never taken from it. It returns the
// request, or what's wrong with it.
func Read(input any, installed []protocol.AgentProvider) (protocol.ProjectRequest, string) {
	in, _ := input.(map[string]any)
	goal, ok := in["goal"].(string)
	if !ok || jsTrim(goal) == "" || units(goal) > GoalLimit || strings.ContainsRune(goal, 0) {
		return protocol.ProjectRequest{}, "Give the team a goal of up to " + strconv.Itoa(GoalLimit) + " characters."
	}
	roles, ok := in["roles"].([]any)
	if !ok {
		return protocol.ProjectRequest{}, "Choose a team."
	}
	mode, _ := in["mode"].(string)
	if len(roles) == 0 || len(roles) > MaxBuilders+2+MaxVerifiers {
		return protocol.ProjectRequest{}, "Invalid team size or mode."
	}
	var team []protocol.ProjectRole
	for _, x := range roles {
		r, _ := x.(map[string]any)
		name, ok := r["role"].(string)
		role := jsTrim(name)
		if !ok || role == "" || strings.HasPrefix(role, "-") || units(name) > 40 || strings.ContainsFunc(name, unicode.IsControl) {
			return protocol.ProjectRequest{}, "Use a role name of up to 40 characters without a leading dash."
		}
		if slices.ContainsFunc(team, func(s protocol.ProjectRole) bool { return strings.ToLower(s.Role) == strings.ToLower(role) }) {
			return protocol.ProjectRequest{}, "Give each role a different name."
		}
		focus, ok := r["focus"].(string)
		if !ok || units(focus) > 240 || strings.ContainsRune(focus, 0) {
			return protocol.ProjectRequest{}, "Use up to 240 characters for each role’s focus."
		}
		provider, _ := r["provider"].(string)
		if !slices.Contains(shared.AgentProviders, provider) || provider == "custom" || !slices.Contains(installed, protocol.AgentProvider(provider)) {
			return protocol.ProjectRequest{}, "Choose an installed CLI for " + role + "."
		}
		model := optional(r, "model")
		if why := providers.ValidateModel("agent", provider, model); why != "" {
			return protocol.ProjectRequest{}, why
		}
		effort := optional(r, "effort")
		if why := providers.ValidateEffort("agent", provider, deref(effort)); why != "" {
			return protocol.ProjectRequest{}, why
		}
		step := protocol.ProjectRole{Role: role, Focus: jsTrim(focus), Provider: protocol.AgentProvider(provider), Model: model}
		if effort != nil {
			e := protocol.AgentEffort(*effort)
			step.Effort = &e
		}
		if k, has := r["kind"]; has && k != nil {
			kind, _ := k.(string)
			rk := protocol.RoleKind(kind)
			if phaseOf(rk) < 0 {
				return protocol.ProjectRequest{}, "Choose plan, build, lead or verify for " + role + "."
			}
			step.Kind = &rk
		}
		if mode == "stages" {
			if x, has := r["stage"]; has && x != nil {
				name, ok := x.(string)
				if !ok || !workflow.ValidStage(name) {
					return protocol.ProjectRequest{}, "Name each stage with up to 40 characters."
				}
				name = jsTrim(name)
				step.Stage = &name
			}
			for key, to := range map[string]**bool{"ask": &step.Ask, "approve": &step.Approve} {
				if b, ok := r[key].(bool); ok && b {
					*to = &b
				}
			}
			if x, has := r["back"]; has && x != nil {
				name, ok := x.(string)
				if !ok || !workflow.ValidStage(name) {
					return protocol.ProjectRequest{}, "Name the stage " + role + " goes back to with up to 40 characters."
				}
				name = jsTrim(name)
				step.Back = &name
			}
		}
		team = append(team, step)
	}
	if mode == "stages" {
		if why := checkStagesRoster(team); why != "" {
			return protocol.ProjectRequest{}, why
		}
	} else if why := checkKinds(team); why != "" {
		return protocol.ProjectRequest{}, why
	}
	if !sizeOK(mode, team) {
		return protocol.ProjectRequest{}, "Invalid team size or mode."
	}
	out := protocol.ProjectRequest{Mode: protocol.ProjectMode(mode), Goal: jsTrim(goal), Roles: team}
	if w, has := in["workflow"]; has && w != nil {
		name, ok := w.(string)
		if !ok || !workflow.ValidName(name) {
			return protocol.ProjectRequest{}, "Unknown workflow."
		}
		out.Workflow = &name
	}
	if x, has := in["rounds"]; has && x != nil {
		n, ok := x.(float64)
		if !ok || n != float64(int(n)) || n < 1 || n > MaxRounds {
			return protocol.ProjectRequest{}, "Choose 1 to " + strconv.Itoa(MaxRounds) + " rounds of checks."
		}
		out.Rounds = &n
	}
	budget, why := ReadBudget(in["budget"])
	if why != "" {
		return protocol.ProjectRequest{}, why
	}
	out.Budget = budget
	return out, ""
}

// optional is a field that may be left out: a string, or what else it is as JSON, which no check
// takes.
func optional(m map[string]any, key string) *string {
	v := m[key]
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		return &s
	}
	b, _ := json.Marshal(v)
	s := string(b)
	return &s
}

// Brief is what the worker in role index is told: the planner defines the split in the project's
// own terms, and each builder sees the same contracts; a verifier sees what was handed off and
// checks it.
func Brief(run *protocol.ProjectRun, index int, git bool) string {
	if staged(run) {
		return stageBrief(run, index, git)
	}
	roles, goal := run.Roles, run.Goal
	stage := StageOf(roles, index)
	role := roles[index]
	builders := indexes(roles, protocol.RoleKindBuild)
	verifiers := indexes(roles, protocol.RoleKindVerify)
	focus := role.Focus
	if focus == "" {
		focus = role.Role
	}
	parts := []string{
		role.Role + " · " + goal,
		"Your focus is " + focus + " Follow the project instructions. Reply in the language of the goal.",
		"Hive Deck manages all hiring and handoffs. Do not hire other workers, send them home or delegate outside this roster.",
	}
	branchOf := func(r protocol.ProjectStep) string {
		if r.Worker != nil && r.Worker.Branch != nil {
			return *r.Worker.Branch
		}
		return "shared folder"
	}
	plans := func() {
		for _, i := range indexes(roles, protocol.RoleKindPlan) {
			parts = append(parts, "Plan from "+roles[i].Role+"\n"+orUndefined(roles[i].Report))
		}
	}
	switch stage {
	case "Solo":
		parts = append(parts, "Scope the goal, do the work yourself, run checks and summarize changes, evidence and open questions.")
	case "Verify":
		plans()
		for _, i := range slices.Concat(builders, indexes(roles, protocol.RoleKindLead)) {
			parts = append(parts, roles[i].Role+" ("+branchOf(roles[i])+")\n"+orUndefined(roles[i].Report))
		}
		where := ""
		if git {
			where = "Inspect the branches named above without committing to them. "
		}
		parts = append(parts, "Check the work against the goal and the plan yourself: read the changes, run the checks and try the result. Do not fix anything or edit files. "+where+
			"Hand off with PASS or FAIL alone on the first line, then the evidence. On FAIL, list each problem, how to see it and what done looks like, so it can be fixed.")
	default:
		lines := make([]string, len(builders))
		for j, i := range builders {
			lines[j] = "- " + roles[i].Role + " — " + roles[i].Focus
		}
		parts = append(parts, "Build assignments (one per person)\n"+strings.Join(lines, "\n"))
		if stage == "Plan" {
			parts = append(parts, "Inspect the project without editing. Scope the requested work, define acceptance criteria and give each builder above a concrete assignment by name. Specify disjoint files, interfaces, dependencies and tests. Resolve overlaps before handing off.")
			if swarmPlans(run) {
				parts = append(parts, "Write the plan as "+PlanFile+" in this shape, with one assignment for each builder above and no file in two assignments. The office checks it and tells you what to fix before anyone builds.\n"+PlanSchema)
			}
		} else {
			plans()
			if a, ok := assignmentOf(run, role.Role); ok && stage == "Build" {
				parts = append(parts, "Your assignment\n"+strings.TrimRight(assignmentText(a), "\n"))
			}
			if stage == "Build" {
				where := "This folder is shared. Touch only your assigned files and preserve others’ work."
				if git {
					where = "Work in your own worktree. Commit your changes on your own branch and report the commit SHA so the lead can integrate it."
				}
				parts = append(parts, "Implement only the assignment for "+role.Role+". Run relevant checks. "+where+" Report files, checks, results and blockers.")
			} else {
				for _, i := range builders {
					parts = append(parts, roles[i].Role+" ("+branchOf(roles[i])+")\n"+orUndefined(roles[i].Report))
				}
				integrate := ""
				if git {
					integrate = "Inspect the local branches and integrate the relevant commits into your own worktree. Leave the other branches and the main checkout intact. "
				}
				parts = append(parts, "Review all contributions against the plan. "+integrate+"Run the combined checks. Summarize the result, test evidence and any outstanding risks. Do not claim completion for missing work.")
			}
		}
	}
	if len(verifiers) > 0 && stage != "Verify" && slices.Contains(fixers(roles), index) {
		var names []string
		for _, i := range verifiers {
			names = append(names, roles[i].Role)
		}
		parts = append(parts, "After you hand off, "+strings.Join(names, " and ")+" will check the work and may send it back to you with what failed. Fix it, check again and hand off again.")
	}
	what, limit := "report", ReportLimit
	switch stage {
	case "Plan":
		what, limit = "plan", PlanLimit
	case "Verify":
		what = "verdict"
	}
	if stage == "Plan" && swarmPlans(run) {
		parts = append(parts, "When ready, you MUST run the following shell command once to hand off "+PlanFile+" (up to "+strconv.Itoa(PlanJSONLimit)+
			" characters). A chat reply alone will not advance the project.\noffice-project < "+PlanFile)
		return strings.Join(parts, "\n\n")
	}
	return strings.Join(append(parts, handoffNote(run, git, what, limit)), "\n\n")
}

// handoffNote is how a worker is told to hand off its what (report, plan or verdict).
func handoffNote(run *protocol.ProjectRun, git bool, what string, limit int) string {
	if git && run.Mode != "solo" {
		return "This brief is also in " + BriefingFile + " in your folder: read it again if you lose track. When ready, write your " + what + " (up to " + strconv.Itoa(limit) +
			" characters) in " + HandoffFile + " and you MUST run the following shell command once to hand it off. A chat reply alone will not advance the project. Neither file is committed.\n" +
			"office-project < " + HandoffFile
	}
	return "When ready, you MUST run the following shell command once to hand off. Replace the example with your actual " + what +
		" (up to " + strconv.Itoa(limit) + " characters). A chat reply alone will not advance the project.\n" +
		"office-project <<'OFFICE_REPORT'\nYour handoff here\nOFFICE_REPORT"
}

// orUndefined is a report as JavaScript puts one that isn't there into a string.
func orUndefined(s *string) string {
	if s == nil {
		return "undefined"
	}
	return *s
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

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

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
