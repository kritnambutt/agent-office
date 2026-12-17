package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// twoParts is a swarm planner's plan.json for request("swarm")'s builders.
const twoParts = `{"summary": "Split by API and UI", "criteria": ["pnpm test passes"], "assignments": [
  {"role": "Developer A", "task": "The API", "files": ["api/server.go"], "tests": ["go test ./api"]},
  {"role": "developer b", "task": "The screens", "files": ["web/app.ts"], "tests": []}]}`

func TestParsePlan(t *testing.T) {
	builders := []string{"Developer A", "Developer B"}
	plan, why := ParsePlan(twoParts, builders)
	if why != "" || plan.Assignments[1].Role != "Developer B" || plan.Assignments[0].Files[0] != "api/server.go" {
		t.Fatalf("%q %+v", why, plan)
	}
	if got := PlanText(plan); !strings.HasPrefix(got, "Split by API and UI\n\nDone when:\n- pnpm test passes\n\nDeveloper A: The API\n  Files: api/server.go\n  Checks: go test ./api") {
		t.Fatalf("text:\n%s", got)
	}
	bad := map[string]string{
		"not json": "plan.json isn't valid",
		`{"summary":"x","criteria":["y"],"assignments":[],"extra":1}`:                                                                                              "unknown field",
		`{"summary":"","criteria":["y"],"assignments":[]}`:                                                                                                         "needs a summary",
		`{"summary":"x","criteria":[],"assignments":[]}`:                                                                                                           "at least one criterion",
		`{"summary":"x","criteria":["y"],"assignments":[{"role":"Tester","task":"t"}]}`:                                                                            "isn't a builder",
		`{"summary":"x","criteria":["y"],"assignments":[{"role":"Developer A","task":"t"},{"role":"Developer A","task":"u"}]}`:                                     "more than one assignment",
		`{"summary":"x","criteria":["y"],"assignments":[{"role":"Developer A","task":" "}]}`:                                                                       "no task",
		`{"summary":"x","criteria":["y"],"assignments":[{"role":"Developer A","task":"t","files":["a.go"]},{"role":"Developer B","task":"u","files":["./a.go"]}]}`: "to both",
		`{"summary":"x","criteria":["y"],"assignments":[{"role":"Developer A","task":"t"}]}`:                                                                       "no assignment for Developer B",
		`{"summary":"x","criteria":["y"],"assignments":[]} {}`:                                                                                                     "one JSON object",
	}
	for in, want := range bad {
		if _, why := ParsePlan(in, builders); !strings.Contains(why, want) {
			t.Errorf("%s: %q, want %q", in, why, want)
		}
	}
}

// A swarm's planner is told to hand off plan.json, and every worker after it to use handoff.md.
func TestSwarmBriefs(t *testing.T) {
	run := &protocol.ProjectRun{Mode: "swarm", Goal: "g", Roles: []protocol.ProjectStep{
		{Role: "Planner", Focus: "Scope"}, {Role: "Developer A", Focus: "API"}, {Role: "Developer B", Focus: "UI"}, {Role: "Lead", Focus: "Review"},
	}}
	plan := Brief(run, 0, true)
	if !strings.Contains(plan, "Write the plan as plan.json") || !strings.Contains(plan, `"assignments"`) || !strings.HasSuffix(plan, "office-project < plan.json") {
		t.Fatalf("planner:\n%s", plan)
	}
	p, _ := ParsePlan(strings.ReplaceAll(twoParts, "developer b", "Developer B"), []string{"Developer A", "Developer B"})
	run.Plan = &p
	b := Brief(run, 1, true)
	if !strings.Contains(b, "Your assignment\nDeveloper A: The API\n  Files: api/server.go\n  Checks: go test ./api") || !strings.HasSuffix(b, "office-project < handoff.md") || !strings.Contains(b, "BRIEFING.md") {
		t.Fatalf("builder:\n%s", b)
	}
	if b := Brief(run, 1, false); !strings.Contains(b, "OFFICE_REPORT") {
		t.Fatalf("without git:\n%s", b)
	}
}

func TestKeepBriefing(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	if err := keepBriefing(dir, "Do the thing"); err != nil {
		t.Fatal(err)
	}
	_ = keepBriefing(dir, "Do the thing again")
	b, _ := os.ReadFile(filepath.Join(dir, BriefingFile))
	ex, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if string(b) != "Do the thing again\n" || strings.Count(string(ex), "/BRIEFING.md") != 1 || !strings.Contains(string(ex), "/handoff.md") {
		t.Fatalf("brief %q exclude %q", b, ex)
	}
	out, _ := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("git sees %q", out)
	}
}

// A budget stops the run once its workers have spent it, and nobody else is hired.
func TestBudget(t *testing.T) {
	if _, why := Read(map[string]any{"mode": "solo", "goal": "g", "roles": request("solo")["roles"], "budget": 0.1}, all); !strings.Contains(why, "budget") {
		t.Fatalf("a tiny budget: %q", why)
	}
	fl := open(t, false)
	spent := 0.0
	fl.p.o.Spent = func(ids []string) float64 { fl.mu.Lock(); defer fl.mu.Unlock(); return spent }
	in := request("swarm")
	in["budget"] = 2.0
	fl.p.Start(read(t, in), "Yo", "", "")
	fl.settle()
	fl.p.Look()
	if r := fl.p.Run(); r.Status != "running" || r.Spent == nil || *r.Spent != 0 {
		t.Fatalf("run %+v", r)
	}
	fl.mu.Lock()
	spent = 2.5
	fl.mu.Unlock()
	if fl.p.Report("1", twoParts) != "" {
		t.Fatal("plan refused")
	}
	fl.settle()
	r := fl.p.Run()
	if r.Status != "stopped" || !strings.Contains(*r.Error, "Budget of $2.00 spent ($2.50)") || len(fl.w.list()) != 1 {
		t.Fatalf("after the budget: %d hires, run %+v", len(fl.w.list()), r)
	}
}
