package project

import (
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func kinded(mode string, kinds ...string) map[string]any {
	var roles []any
	for i, k := range kinds {
		roles = append(roles, map[string]any{"role": "R" + string(rune('A'+i)), "focus": k + " it", "provider": "claude", "kind": k})
	}
	return map[string]any{"mode": mode, "goal": "Fix the login bug", "roles": roles, "workflow": "bugfix", "rounds": 2.0}
}

func TestReadKinds(t *testing.T) {
	r := read(t, kinded("solo", "build", "verify"))
	if *r.Workflow != "bugfix" || *r.Rounds != 2 || *r.Roles[1].Kind != protocol.RoleKindVerify {
		t.Fatalf("%+v", r)
	}
	for _, bad := range []map[string]any{
		kinded("solo", "build", "build"),
		kinded("solo", "verify"),
		kinded("team", "verify", "build", "lead"),
		kinded("solo", "build", "verify", "verify", "verify"),
		kinded("team", "plan", "build", "lead", "lead"),
		kinded("swarm", "plan", "lead"),
	} {
		if _, why := Read(bad, all); why == "" {
			t.Errorf("took %v", bad["roles"])
		}
	}
	mixed := kinded("team", "plan", "build", "lead")
	delete(mixed["roles"].([]any)[1].(map[string]any), "kind")
	if _, why := Read(mixed, all); why == "" {
		t.Error("took a roster with some kinds left out")
	}
	for _, x := range []any{0.0, 6.0, 1.5, "2"} {
		in := kinded("solo", "build")
		in["rounds"] = x
		if _, why := Read(in, all); why == "" {
			t.Errorf("took %v rounds", x)
		}
	}
	in := kinded("solo", "build")
	in["workflow"] = "../etc"
	if _, why := Read(in, all); why == "" {
		t.Error("took a bad workflow name")
	}
	// Eight builders between a planner and a lead is the most a swarm takes.
	big := []string{"plan"}
	for range 8 {
		big = append(big, "build")
	}
	if _, why := Read(kinded("swarm", append(big, "lead", "verify")...), all); why != "" {
		t.Fatal(why)
	}
	if _, why := Read(kinded("swarm", append(big, "build", "lead")...), all); why == "" {
		t.Fatal("took nine builders")
	}
}

// A solo with a verifier: FAIL goes back to the solo worker with what failed, its new handoff
// goes back to the verifier, and PASS ends the run.
func TestVerifierLoop(t *testing.T) {
	fl := open(t, false)
	var fails []string
	fl.p.o.Failed = func(run protocol.ProjectRun, who, report string) { fails = append(fails, who+": "+report) }
	ended := make(chan protocol.ProjectRun, 1)
	fl.p.o.Ended = func(run protocol.ProjectRun) { ended <- run }
	if why := fl.p.Start(read(t, kinded("solo", "build", "verify")), "Yo", "", "Reproduce it first."); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	hires := fl.w.list()
	if len(hires) != 1 || !strings.Contains(hires[0].Prompt, "Scope the goal, do the work yourself") ||
		!strings.Contains(hires[0].Prompt, "RB will check the work") || !strings.HasSuffix(hires[0].Prompt, "How this kind of work is done here (bugfix)\nReproduce it first.") {
		t.Fatalf("solo brief:\n%s", hires[0].Prompt)
	}
	if why := fl.p.Report("1", "Fixed it in auth.go"); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	hires = fl.w.list()
	if len(hires) != 2 || !strings.Contains(hires[1].Prompt, "RA (shared folder)\nFixed it in auth.go") || !strings.Contains(hires[1].Prompt, "PASS or FAIL alone on the first line") {
		t.Fatalf("verifier brief:\n%s", hires[1].Prompt)
	}
	if why := fl.p.Report("2", "It still fails"); !strings.Contains(why, "PASS or FAIL") {
		t.Fatalf("a handoff without a verdict: %q", why)
	}
	if why := fl.p.Report("2", "FAIL\nThe token is never refreshed."); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	run := fl.p.Run()
	if run.Status != "running" || run.Roles[0].Report != nil || *run.Roles[0].Round != 1 || *run.Roles[1].Verdict != "fail" {
		t.Fatalf("after FAIL: %+v", run)
	}
	if len(fl.w.prompts) != 1 || !strings.HasPrefix(fl.w.prompts[0], "1: The checks failed (round 1 of 2).") || !strings.Contains(fl.w.prompts[0], "never refreshed") {
		t.Fatalf("prompts %q", fl.w.prompts)
	}
	if len(fails) != 1 || !strings.HasPrefix(fails[0], "RB: FAIL") {
		t.Fatalf("failed %q", fails)
	}
	fl.p.Report("1", "Now it refreshes the token")
	fl.settle()
	if len(fl.w.prompts) != 2 || !strings.HasPrefix(fl.w.prompts[1], "2: RA handed off again\nNow it refreshes") || len(fl.w.list()) != 2 {
		t.Fatalf("recheck %q", fl.w.prompts)
	}
	fl.p.Report("2", "PASS: logged in twice, token refreshed.")
	fl.settle()
	if run := fl.p.Run(); run.Status != "done" || run.Failed != nil {
		t.Fatalf("after PASS: %+v", run)
	}
	if r := <-ended; r.Status != "done" {
		t.Fatal(r.Status)
	}
	// The run, verdicts and rounds come back after a restart.
	fl.p.Close()
	again := Open(fl.options(fl.p.o.DataDir, false))
	defer again.Close()
	if r := again.Run(); r == nil || *r.Roles[1].Verdict != "pass" || *r.Roles[0].Round != 1 || *r.Workflow != "bugfix" {
		t.Fatalf("restored %+v", r)
	}
}

// Rounds run out: the run ends failed. A fixer that has left is hired again with the news.
func TestVerifierRoundsAndRehire(t *testing.T) {
	fl := open(t, true)
	in := kinded("team", "plan", "build", "lead", "verify")
	in["rounds"] = 1.0
	fl.p.Start(read(t, in), "Yo", "", "")
	fl.settle()
	fl.p.Report("1", "Plan")
	fl.settle()
	fl.p.Report("2", "Built")
	fl.settle()
	fl.p.Report("3", "Integrated")
	fl.settle()
	if h := fl.w.list(); len(h) != 4 || !strings.Contains(h[3].Prompt, "RC (topic-3)\nIntegrated") || !strings.Contains(h[3].Prompt, "Inspect the branches") {
		t.Fatalf("verifier: %d", len(h))
	}
	fl.w.gone = map[string]bool{"3": true}
	fl.p.Report("4", "FAIL broken build")
	fl.settle()
	h := fl.w.list()
	if len(h) != 5 || h[4].Hire.Prompt == "" || !strings.Contains(h[4].Prompt, "The checks failed (round 1 of 1).") {
		t.Fatalf("the lead wasn't hired again: %d", len(h))
	}
	fl.p.Report("5", "Fixed the build")
	fl.settle()
	fl.p.Report("4", "FAIL still broken")
	fl.settle()
	if run := fl.p.Run(); run.Status != "done" || run.Failed == nil || !*run.Failed {
		t.Fatalf("rounds ran out: %+v", run)
	}
}
