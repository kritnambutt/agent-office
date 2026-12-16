package project

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/providers"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// The limits in src/shared/project.ts.
const (
	MaxBuilders = 4
	GoalLimit   = 5000
	PlanLimit   = 4000
	ReportLimit = 2000
)

// Stage is a role's part: Solo, Plan, Build or Review.
func Stage(count, i int) string {
	switch {
	case count == 1:
		return "Solo"
	case i == 0:
		return "Plan"
	case i == count-1:
		return "Review"
	}
	return "Build"
}

func limitOf(count, i int) int {
	if Stage(count, i) == "Plan" {
		return PlanLimit
	}
	return ReportLimit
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
	n := len(roles)
	if !(mode == "solo" && n == 1 || mode == "team" && n == 3 || mode == "swarm" && n >= 4 && n <= MaxBuilders+2) {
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
		team = append(team, step)
	}
	return protocol.ProjectRequest{Mode: protocol.ProjectMode(mode), Goal: jsTrim(goal), Roles: team}, ""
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
// own terms, and each builder sees the same contracts.
func Brief(run *protocol.ProjectRun, index int, git bool) string {
	roles, goal := run.Roles, run.Goal
	stage := Stage(len(roles), index)
	role := roles[index]
	var builders []protocol.ProjectStep
	if len(roles) > 2 {
		builders = roles[1 : len(roles)-1]
	}
	focus := role.Focus
	if focus == "" {
		focus = role.Role
	}
	parts := []string{
		role.Role + " · " + goal,
		"Your focus is " + focus + " Follow the project instructions. Reply in the language of the goal.",
		"Agent Office manages all hiring and handoffs. Do not hire other workers, send them home or delegate outside this roster.",
	}
	if stage == "Solo" {
		parts = append(parts, "Scope the goal, do the work yourself, run checks and summarize changes, evidence and open questions.")
	} else {
		lines := make([]string, len(builders))
		for i, r := range builders {
			lines[i] = "- " + r.Role + " — " + r.Focus
		}
		parts = append(parts, "Build assignments (one per person)\n"+strings.Join(lines, "\n"))
		if stage == "Plan" {
			parts = append(parts, "Inspect the project without editing. Scope the requested work, define acceptance criteria and give each builder above a concrete assignment by name. Specify disjoint files, interfaces, dependencies and tests. Resolve overlaps before handing off.")
		} else {
			parts = append(parts, "Plan from "+roles[0].Role+"\n"+orUndefined(roles[0].Report))
			if stage == "Build" {
				where := "This folder is shared. Touch only your assigned files and preserve others’ work."
				if git {
					where = "Work in your own worktree. Commit your changes on your own branch and report the commit SHA so the lead can integrate it."
				}
				parts = append(parts, "Implement only the assignment for "+role.Role+". Run relevant checks. "+where+" Report files, checks, results and blockers.")
			} else {
				for _, r := range builders {
					branch := "shared folder"
					if r.Worker != nil && r.Worker.Branch != nil {
						branch = *r.Worker.Branch
					}
					parts = append(parts, r.Role+" ("+branch+")\n"+orUndefined(r.Report))
				}
				integrate := ""
				if git {
					integrate = "Inspect the local branches and integrate the relevant commits into your own worktree. Leave the other branches and the main checkout intact. "
				}
				parts = append(parts, "Review all contributions against the plan. "+integrate+"Run the combined checks. Summarize the result, test evidence and any outstanding risks. Do not claim completion for missing work.")
			}
		}
	}
	what, limit := "report", ReportLimit
	if stage == "Plan" {
		what, limit = "plan", PlanLimit
	}
	parts = append(parts, "When ready, you MUST run the following shell command once to hand off. Replace the example with your actual "+what+
		" (up to "+strconv.Itoa(limit)+" characters). A chat reply alone will not advance the project.\n"+
		"office-project <<'OFFICE_REPORT'\nYour handoff here\nOFFICE_REPORT")
	return strings.Join(parts, "\n\n")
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
