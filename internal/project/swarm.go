package project

// What a swarm adds to a team (plan PR 25): the planner hands off plan.json, which the office checks
// before any builder is hired; each worker's brief is also kept as BRIEFING.md in its worktree, with
// its handoff written to handoff.md beside it; and a run can have a budget, after which it stops.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	// PlanJSONLimit is how long a swarm's plan.json may be.
	PlanJSONLimit = 12000
	// The budget a run can be given, in US dollars.
	MinBudget = 0.5
	MaxBudget = 500
)

// The files a worker keeps in its worktree for a team or swarm; never committed.
const (
	BriefingFile = "BRIEFING.md"
	HandoffFile  = "handoff.md"
	PlanFile     = "plan.json"
)

// PlanSchema is plan.json's shape, as the planner is told it.
const PlanSchema = `{
  "summary": "what will be built, in a few sentences",
  "criteria": ["what done looks like, as a check anyone can run or see"],
  "assignments": [
    {"role": "<a builder's role, exactly as named above>", "task": "what to do", "files": ["the files it may change"], "tests": ["the checks it runs"]}
  ]
}`

// swarmPlans is whether a run's planner hands off plan.json: a swarm's does.
func swarmPlans(run *protocol.ProjectRun) bool { return run.Mode == "swarm" }

// ParsePlan checks a planner's plan.json against the run's builders: every builder gets exactly one
// assignment with a task, no file belongs to two assignments, and there's a summary and at least
// one criterion. It returns the plan, or what's wrong with it, for the planner to fix.
func ParsePlan(text string, builders []string) (protocol.ProjectPlan, string) {
	var raw struct {
		Summary     *string `json:"summary"`
		Criteria    []string
		Assignments []struct {
			Role  string
			Task  string
			Files []string
			Tests []string
		}
	}
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(text)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return protocol.ProjectPlan{}, "plan.json isn't valid: " + err.Error() + ". Hand off the JSON object alone, in this shape:\n" + PlanSchema
	}
	if dec.More() {
		return protocol.ProjectPlan{}, "Hand off one JSON object, with nothing after it."
	}
	plan := protocol.ProjectPlan{Criteria: []string{}, Assignments: []protocol.ProjectAssignment{}}
	if raw.Summary == nil || jsTrim(*raw.Summary) == "" {
		return plan, "plan.json needs a summary."
	}
	plan.Summary = jsTrim(*raw.Summary)
	for _, c := range raw.Criteria {
		if c = jsTrim(c); c != "" {
			plan.Criteria = append(plan.Criteria, c)
		}
	}
	if len(plan.Criteria) == 0 {
		return plan, "plan.json needs at least one criterion: what done looks like."
	}
	owner := map[string]string{}
	for _, a := range raw.Assignments {
		role := jsTrim(a.Role)
		i := slices.IndexFunc(builders, func(b string) bool { return strings.EqualFold(b, role) })
		if i < 0 {
			return plan, fmt.Sprintf("plan.json assigns %q, which isn't a builder here. The builders are: %s.", role, strings.Join(builders, ", "))
		}
		role = builders[i]
		if slices.ContainsFunc(plan.Assignments, func(x protocol.ProjectAssignment) bool { return x.Role == role }) {
			return plan, "plan.json gives " + role + " more than one assignment: merge them."
		}
		if jsTrim(a.Task) == "" {
			return plan, "plan.json gives " + role + " no task."
		}
		out := protocol.ProjectAssignment{Role: role, Task: jsTrim(a.Task), Files: []string{}, Tests: []string{}}
		for _, f := range a.Files {
			f = filepath.ToSlash(filepath.Clean(jsTrim(f)))
			if f == "." || f == "" {
				continue
			}
			if other, taken := owner[f]; taken && other != role {
				return plan, "plan.json gives " + f + " to both " + other + " and " + role + ": give each file to one builder."
			}
			owner[f] = role
			out.Files = append(out.Files, f)
		}
		for _, t := range a.Tests {
			if t = jsTrim(t); t != "" {
				out.Tests = append(out.Tests, t)
			}
		}
		plan.Assignments = append(plan.Assignments, out)
	}
	for _, b := range builders {
		if !slices.ContainsFunc(plan.Assignments, func(x protocol.ProjectAssignment) bool { return x.Role == b }) {
			return plan, "plan.json has no assignment for " + b + "."
		}
	}
	return plan, ""
}

// PlanText is a plan as the later briefs and the board show it.
func PlanText(plan protocol.ProjectPlan) string {
	var b strings.Builder
	b.WriteString(plan.Summary + "\n\nDone when:\n")
	for _, c := range plan.Criteria {
		b.WriteString("- " + c + "\n")
	}
	for _, a := range plan.Assignments {
		b.WriteString("\n" + assignmentText(a))
	}
	return strings.TrimRight(b.String(), "\n")
}

func assignmentText(a protocol.ProjectAssignment) string {
	s := a.Role + ": " + a.Task + "\n"
	if len(a.Files) > 0 {
		s += "  Files: " + strings.Join(a.Files, ", ") + "\n"
	}
	if len(a.Tests) > 0 {
		s += "  Checks: " + strings.Join(a.Tests, "; ") + "\n"
	}
	return s
}

// assignmentOf is role's assignment in the run's plan, if it has one.
func assignmentOf(run *protocol.ProjectRun, role string) (protocol.ProjectAssignment, bool) {
	if run.Plan == nil {
		return protocol.ProjectAssignment{}, false
	}
	i := slices.IndexFunc(run.Plan.Assignments, func(a protocol.ProjectAssignment) bool { return a.Role == role })
	if i < 0 {
		return protocol.ProjectAssignment{}, false
	}
	return run.Plan.Assignments[i], true
}

// builderNames is the run's builders' roles.
func builderNames(roles []protocol.ProjectStep) []string {
	var out []string
	for _, i := range indexes(roles, protocol.RoleKindBuild) {
		out = append(out, roles[i].Role)
	}
	return out
}

// keepBriefing writes a worker's brief to BRIEFING.md in its worktree and keeps the swarm's files
// out of git there. A worktree it can't write to is left alone: the brief went in the prompt too.
func keepBriefing(dir, brief string) error {
	if dir == "" {
		return nil
	}
	if err := os.WriteFile(filepath.Join(dir, BriefingFile), []byte(brief+"\n"), 0o644); err != nil {
		return err
	}
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--git-path", "info/exclude").Output()
	if err != nil {
		return nil
	}
	exclude := strings.TrimSpace(string(out))
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(dir, exclude)
	}
	have, _ := os.ReadFile(exclude)
	var add []string
	for _, f := range []string{BriefingFile, HandoffFile, PlanFile} {
		if !slices.Contains(strings.Split(string(have), "\n"), "/"+f) {
			add = append(add, "/"+f)
		}
	}
	if len(add) == 0 {
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(exclude), 0o755)
	fh, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil
	}
	defer fh.Close()
	prefix := ""
	if len(have) > 0 && !strings.HasSuffix(string(have), "\n") {
		prefix = "\n"
	}
	_, _ = fh.WriteString(prefix + "# Agent Office's team files\n" + strings.Join(add, "\n") + "\n")
	return nil
}

// ReadBudget is a request's budget, if it has one: a number of dollars in range.
func ReadBudget(v any) (*float64, string) {
	if v == nil {
		return nil, ""
	}
	n, ok := v.(float64)
	if !ok || n < MinBudget || n > MaxBudget || n != n {
		return nil, "Choose a budget of $" + strconv.FormatFloat(MinBudget, 'f', -1, 64) + " to $" + strconv.Itoa(MaxBudget) + ", or none."
	}
	return &n, ""
}

// spentLocked is what the run's workers have spent, as the office counts it (0 without Spent); p.mu
// is held.
func (p *Project) spentLocked(run *protocol.ProjectRun) float64 {
	if p.o.Spent == nil {
		return 0
	}
	var ids []string
	for _, r := range run.Roles {
		if r.Worker != nil {
			ids = append(ids, r.Worker.Id)
		}
	}
	for _, f := range run.Forks {
		ids = append(ids, f.Worker.Id)
	}
	if len(ids) == 0 {
		return 0
	}
	return p.o.Spent(ids)
}

// checkBudget notes what the run has spent and stops it once its budget is spent; it says whether
// the run was stopped. p.mu is held.
func (p *Project) checkBudget(run *protocol.ProjectRun) (stopped, changed bool) {
	if run.Budget == nil || p.o.Spent == nil {
		return false, false
	}
	spent := float64(int(p.spentLocked(run)*100+0.5)) / 100
	if run.Spent == nil || *run.Spent != spent {
		run.Spent, changed = &spent, true
	}
	if spent < *run.Budget || run.Status != "running" {
		return false, changed
	}
	why := fmt.Sprintf("Budget of $%.2f spent ($%.2f).", *run.Budget, spent)
	run.Status, run.Error = "stopped", &why
	p.stopWatching()
	if p.board != nil {
		_, _ = p.board.Post("office", "control", why+" The run stopped: hand off what you have.")
	}
	p.toast("Project stopped: "+why, "warn")
	return true, true
}
