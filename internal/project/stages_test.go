package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// staging is a stages request: each role as "Stage/kind", with "+ask" or "+approve" after it.
func staging(roles ...string) map[string]any {
	var list []any
	for i, r := range roles {
		stage, rest, _ := strings.Cut(r, "/")
		kind, flags, _ := strings.Cut(rest, "+")
		m := map[string]any{"role": "R" + string(rune('A'+i)), "focus": stage + " it.", "provider": "claude", "kind": kind, "stage": stage}
		if flags != "" {
			m[flags] = true
		}
		list = append(list, m)
	}
	return map[string]any{"mode": "stages", "goal": "ทำเว็บจองห้อง", "roles": list, "workflow": "web-app", "rounds": 2.0}
}

func TestReadStages(t *testing.T) {
	r := read(t, staging("Grill me/plan+ask", "Spec/plan+approve", "Build/build", "Build/build", "Check/verify", "Review/verify", "Review/verify", "Review/verify", "Enhance/build"))
	if *r.Roles[0].Stage != "Grill me" || !*r.Roles[0].Ask || !*r.Roles[1].Approve || r.Roles[2].Ask != nil {
		t.Fatalf("%+v", r.Roles[:3])
	}
	for _, bad := range []map[string]any{
		staging("Check/verify", "Build/build"),
		staging("Build/build", "Spec/plan", "Build/build"),
		staging("Build/build", "Build/verify"),
		staging("A/build", "A/build", "A/build", "A/build", "A/build"),
	} {
		if _, why := Read(bad, all); why == "" {
			t.Errorf("took %v", bad["roles"])
		}
	}
	noKind := staging("A/build", "B/build")
	delete(noKind["roles"].([]any)[1].(map[string]any), "kind")
	if _, why := Read(noKind, all); why == "" {
		t.Error("took a stages role without a kind")
	}
	// Outside a stages run, a stage and its flags are dropped.
	team := kinded("team", "plan", "build", "lead")
	team["roles"].([]any)[0].(map[string]any)["stage"] = "x"
	team["roles"].([]any)[0].(map[string]any)["ask"] = true
	if r := read(t, team); r.Roles[0].Stage != nil || r.Roles[0].Ask != nil {
		t.Fatalf("%+v", r.Roles[0])
	}
}

// A stages run goes one stage at a time: an interview that asks, a spec that waits for the
// person (who sends it back once, then approves), two builders together on the spec's branch, a
// check that fails once and sends the builders back, and a last stage that starts from their work.
func TestStagesRun(t *testing.T) {
	fl := open(t, true)
	if why := fl.p.Start(read(t, staging("Grill me/plan+ask", "Spec/plan+approve", "Build/build", "Build/build", "Check/verify", "Enhance/build")), "Yo", "", ""); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	hires := fl.w.list()
	if len(hires) != 1 {
		t.Fatalf("%d hires at the start", len(hires))
	}
	if b := hires[0].Prompt; !strings.Contains(b, "1. Grill me: RA  ← you are here") || !strings.Contains(b, "interview them") ||
		!strings.Contains(b, "2. Spec: RB (the person approves it)") || !strings.Contains(b, "4. Check: RE (checks Build)") || strings.Contains(b, "merge") {
		t.Fatalf("first brief:\n%s", b)
	}
	if fl.p.board != nil {
		t.Fatal("a stages run got a board")
	}
	report := func(id, text string) {
		t.Helper()
		if why := fl.p.Report(id, text); why != "" {
			t.Fatalf("%s: %s", id, why)
		}
		fl.settle()
	}
	report("1", "We agreed on rooms, slots and email reminders.")
	hires = fl.w.list()
	if len(hires) != 2 || !strings.Contains(hires[1].Prompt, "Grill me · RA (topic-1)\nWe agreed") || !strings.Contains(hires[1].Prompt, "merge topic-1") {
		t.Fatalf("spec brief:\n%s", hires[1].Prompt)
	}
	report("2", "Spec in docs/spec.md")
	run := fl.p.Run()
	if run.Waiting == nil || *run.Waiting != "Spec" || len(fl.w.list()) != 2 || run.Status != "running" {
		t.Fatalf("not waiting for the spec's OK: %+v", run)
	}
	if why := fl.p.Approve("Build", ""); why == "" {
		t.Fatal("approved a stage that isn't waiting")
	}
	if why := fl.p.Approve("Spec", "Add a cancel flow."); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	if run := fl.p.Run(); run.Waiting != nil || run.Roles[1].Report != nil || !strings.Contains(fl.w.prompts[len(fl.w.prompts)-1], "Add a cancel flow.") {
		t.Fatalf("spec not sent back: %+v %v", run, fl.w.prompts)
	}
	report("2", "Spec with a cancel flow in docs/spec.md")
	if why := fl.p.Approve("Spec", ""); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	hires = fl.w.list()
	if len(hires) != 4 || !strings.Contains(hires[2].Prompt, "Working on this stage at the same time as you") || !strings.Contains(hires[3].Prompt, "merge topic-2") ||
		!strings.Contains(hires[2].Prompt, "Check will check your work") {
		t.Fatalf("builders: %d\n%s", len(hires), hires[2].Prompt)
	}
	report("3", "Rooms done")
	if len(fl.w.list()) != 4 {
		t.Fatal("the check started before both builders handed off")
	}
	report("4", "Slots done")
	hires = fl.w.list()
	if len(hires) != 5 || !strings.Contains(hires[4].Prompt, "Inspect topic-3 and topic-4") {
		t.Fatalf("check brief:\n%s", hires[4].Prompt)
	}
	report("5", "FAIL\nNo reminder email.")
	run = fl.p.Run()
	if run.Roles[2].Report != nil || run.Roles[3].Report != nil || run.Roles[4].Report != nil || *run.Roles[2].Round != 1 {
		t.Fatalf("build not sent back: %+v", run.Roles)
	}
	report("3", "Rooms fixed")
	report("4", "Reminder added")
	if last := fl.w.prompts[len(fl.w.prompts)-1]; !strings.HasPrefix(last, "5: ") || !strings.Contains(last, "Reminder added") {
		t.Fatalf("checker not asked again: %s", last)
	}
	report("5", "PASS\nAll good.")
	hires = fl.w.list()
	if len(hires) != 6 || !strings.Contains(hires[5].Prompt, "merge topic-3 and topic-4") {
		t.Fatalf("enhance brief:\n%s", hires[5].Prompt)
	}
	report("6", "Polished")
	if run := fl.p.Run(); run.Status != "done" || run.Failed != nil {
		t.Fatalf("%+v", run)
	}
}

// A run waiting on the person is kept as it was across a restart, without an error to retry.
func TestStagesWaitingKept(t *testing.T) {
	fl := open(t, false)
	if why := fl.p.Start(read(t, staging("Story/plan+approve", "Board/build")), "Yo", "", ""); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	if why := fl.p.Report("1", "Story in docs/story.md"); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	data, err := os.ReadFile(filepath.Join(fl.p.o.DataDir, "project-command.json"))
	if err != nil || !strings.Contains(string(data), `"waiting":"Story"`) {
		t.Fatalf("%s %v", data, err)
	}
	again := Open(fl.options(fl.p.o.DataDir, false))
	defer again.Close()
	run := again.Run()
	if run.Waiting == nil || *run.Waiting != "Story" || run.Error != nil || run.Mode != "stages" || *run.Roles[0].Stage != "Story" {
		t.Fatalf("%+v", run)
	}
	if why := again.Approve("Story", ""); why != "" {
		t.Fatal(why)
	}
	again.Settle()
	if r := again.Run(); !*r.Roles[0].Approved || r.Waiting != nil {
		t.Fatalf("%+v", r)
	}
}

// A NO can go back further than the stage before: every stage from there runs again, the target
// told why and the ones after it asked again when their turn comes (the person's approval too).
func TestStagesBack(t *testing.T) {
	fl := open(t, false)
	in := staging("Brainstorm/build", "Discuss/plan+approve", "Delegate/build", "Evaluate/verify", "Final/build")
	roles := in["roles"].([]any)
	roles[1].(map[string]any)["back"] = "Brainstorm"
	roles[3].(map[string]any)["back"] = "Discuss"
	if why := fl.p.Start(read(t, in), "Yo", "", ""); why != "" {
		t.Fatal(why)
	}
	fl.settle()
	if b := fl.w.list()[0].Prompt; !strings.Contains(b, "(the person approves it; NO goes back to Brainstorm)") || !strings.Contains(b, "(checks Delegate; NO goes back to Discuss)") {
		t.Fatalf("brief:\n%s", b)
	}
	step := func(id, text string) {
		t.Helper()
		if why := fl.p.Report(id, text); why != "" {
			t.Fatalf("%s: %s", id, why)
		}
		fl.settle()
	}
	approve := func(notes string) {
		t.Helper()
		if why := fl.p.Approve("Discuss", notes); why != "" {
			t.Fatal(why)
		}
		fl.settle()
	}
	last := func() string { return fl.w.prompts[len(fl.w.prompts)-1] }
	step("1", "Three ideas")
	step("2", "Concept A")
	approve("None of these, think bigger.")
	if run := fl.p.Run(); run.Roles[0].Report != nil || run.Roles[1].Report != nil || run.Roles[1].Again == nil || !strings.HasPrefix(last(), "1: ") {
		t.Fatalf("not back at Brainstorm: %+v %s", run.Roles[:2], last())
	}
	step("1", "Bigger ideas")
	if !strings.HasPrefix(last(), "2: ") || !strings.Contains(last(), "Bigger ideas") {
		t.Fatalf("Discuss not asked again: %s", last())
	}
	step("2", "Concept B")
	if run := fl.p.Run(); run.Waiting == nil {
		t.Fatal("the new concept wasn't put to the person again")
	}
	approve("")
	step("3", "Tasks handed out")
	step("4", "FAIL\nMajor issues")
	if run := fl.p.Run(); run.Roles[1].Report != nil || run.Roles[2].Again == nil || run.Roles[0].Report == nil || !strings.HasPrefix(last(), "2: ") {
		t.Fatalf("not back at Discuss: %+v", run.Roles)
	}
	step("2", "Concept C")
	approve("")
	step("3", "Tasks again")
	if !strings.HasPrefix(last(), "4: ") {
		t.Fatalf("Evaluate not asked again: %s", last())
	}
	step("4", "PASS")
	if len(fl.w.list()) != 5 {
		t.Fatalf("%d hires: workers sent back should be asked again, not hired again", len(fl.w.list()))
	}
	step("5", "Done")
	if run := fl.p.Run(); run.Status != "done" {
		t.Fatalf("%+v", run)
	}
}
