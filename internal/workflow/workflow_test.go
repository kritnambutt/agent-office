package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/smallmodel"
)

func TestBuiltinsCheck(t *testing.T) {
	for _, w := range Builtins() {
		if why := Check(&w); why != "" {
			t.Errorf("%s: %s", w.Name, why)
		}
		if got := Fit(w.Shape, w.Roles); got != w.Shape {
			t.Errorf("%s is %s but its roles fit %s", w.Name, w.Shape, got)
		}
	}
}

func TestChoose(t *testing.T) {
	list := Builtins()
	for _, c := range []struct{ goal, workflow, mode string }{
		{"แก้บั๊กหน้า login ที่ค้างตอนกดปุ่ม", "bugfix", "solo"},
		{"Build a booking website with a calendar page, an admin dashboard and a REST API", "web-app", "stages"},
		{"ทำหนังสั้น 1 นาทีเรื่องแมวหาบ้าน", "film", "swarm"},
		{"ทำการ์ตูน stickman 3 ฉาก", "animation", "stages"},
		{"Refactor the payments module into smaller packages", "refactor", "solo"},
		{"Make the header blue", "general", "solo"},
		{"Add a settings page and an export button and a dark theme to the app", "general", "swarm"},
		{"กำหนดขอบเขตและสเปคสำหรับระบบจองห้องประชุม", "scope", "team"},
	} {
		p := Choose(c.goal, list)
		if p.Workflow != c.workflow || string(p.Mode) != c.mode || p.Why == "" {
			t.Errorf("%q: %s %s (%s)", c.goal, p.Workflow, p.Mode, p.Why)
		}
		w := protocol.Workflow{Name: "x", Label: "x", Shape: p.Mode, Roles: p.Roles}
		if why := Check(&w); why != "" || Fit(p.Mode, p.Roles) != p.Mode {
			t.Errorf("%q: the pick doesn't run: %s", c.goal, why)
		}
	}
	// A swarm gets a builder per part, up to the limit.
	p := Choose("Build an app:\n- login\n- feed\n- profile\n- search\n- chat", list)
	builders := 0
	for _, r := range p.Roles {
		if r.Kind == protocol.RoleKindBuild {
			builders++
		}
	}
	if p.Mode != "swarm" || builders != 5 {
		t.Fatalf("%s with %d builders", p.Mode, builders)
	}
}

// A stages workflow keeps its roles as written, in order, whatever the goal says.
func TestStages(t *testing.T) {
	w, _ := Find(Builtins(), "web-app")
	p := Use("ทำเว็บจองห้อง แยกกัน frontend, backend, admin", w)
	if p.Mode != "stages" || len(p.Roles) != len(w.Roles) || !strings.Contains(p.Why, "You chose Web app. It runs in 8 stages") ||
		*p.Roles[0].Stage != "Grill me" || !*p.Roles[0].Ask || !*p.Roles[1].Approve {
		t.Fatalf("%+v", p)
	}
	stage := func(s string) *string { return &s }
	ok := protocol.Workflow{Name: "x", Label: "x", Shape: "stages", Roles: []protocol.WorkflowRole{
		{Role: "A", Kind: "build", Stage: stage(" One ")}, {Role: "B", Kind: "verify", Stage: stage("Two")}, {Role: "C", Kind: "build"},
	}}
	yes := true
	ok.Roles = append(ok.Roles, protocol.WorkflowRole{Role: "D", Kind: "plan", Approve: &yes, Back: stage(" one ")}, protocol.WorkflowRole{Role: "E", Kind: "verify", Back: stage("C")})
	if why := Check(&ok); why != "" || *ok.Roles[0].Stage != "One" || *ok.Roles[3].Back != "one" {
		t.Fatal(why)
	}
	for _, bad := range [][]protocol.WorkflowRole{
		{{Role: "A", Kind: "verify"}, {Role: "B", Kind: "build"}},
		{{Role: "A", Kind: "build", Stage: stage("S")}, {Role: "B", Kind: "build"}, {Role: "C", Kind: "build", Stage: stage("S")}},
		{{Role: "A", Kind: "build", Stage: stage("S")}, {Role: "B", Kind: "verify", Stage: stage("S")}},
		{{Role: "A", Kind: "build", Stage: stage(strings.Repeat("s", 41))}},
		// Going back: only from a check or an approval, only to an earlier stage of work.
		{{Role: "A", Kind: "build"}, {Role: "B", Kind: "build", Back: stage("A")}},
		{{Role: "A", Kind: "build"}, {Role: "B", Kind: "verify", Back: stage("C")}, {Role: "C", Kind: "build"}},
		{{Role: "A", Kind: "build"}, {Role: "B", Kind: "verify"}, {Role: "C", Kind: "verify", Back: stage("B")}},
		{{Role: "A", Kind: "build"}, {Role: "B", Kind: "verify", Back: stage("B")}},
	} {
		w := protocol.Workflow{Name: "x", Label: "x", Shape: "stages", Roles: bad}
		if Check(&w) == "" {
			t.Errorf("took %+v", bad)
		}
	}
	// Outside stages, a stage and its flags are dropped.
	team := protocol.Workflow{Name: "x", Label: "x", Shape: "solo", Roles: []protocol.WorkflowRole{{Role: "A", Kind: "build", Stage: stage("S"), Ask: &yes}}}
	if Check(&team) != "" || team.Roles[0].Stage != nil || team.Roles[0].Ask != nil {
		t.Fatalf("%+v", team.Roles[0])
	}
}

func TestSaveListDelete(t *testing.T) {
	machine, floor := t.TempDir(), t.TempDir()
	mine := protocol.Workflow{Name: "bugfix", Label: "My bug fix", About: "Mine", Keywords: []string{" bug ", ""}, Shape: "solo",
		Roles: []protocol.WorkflowRole{{Role: "Fixer", Focus: "Fix it", Kind: "build", Prefer: []protocol.AgentProvider{"codex"}}}}
	if err := Save(machine, mine); err != nil {
		t.Fatal(err)
	}
	extra := mine
	extra.Name, extra.Label = "qa", "QA"
	if err := Save(floor, extra); err != nil {
		t.Fatal(err)
	}
	list := List(machine, floor)
	got, _ := Find(list, "bugfix")
	if got.Label != "My bug fix" || *got.Source != "machine" || len(got.Keywords) != 1 || got.Keywords[0] != "bug" {
		t.Fatalf("%+v", got)
	}
	if qa, ok := Find(list, "qa"); !ok || *qa.Source != "floor" || len(list) != len(Builtins())+1 {
		t.Fatal("the floor's workflow is missing")
	}
	for _, bad := range []func(w *protocol.Workflow){
		func(w *protocol.Workflow) { w.Name = "Bad Name" },
		func(w *protocol.Workflow) { w.Shape = "crowd" },
		func(w *protocol.Workflow) { w.Roles = nil },
		func(w *protocol.Workflow) { w.Roles[0].Kind = "verify" },
		func(w *protocol.Workflow) { w.Roles[0].Prefer = []protocol.AgentProvider{"custom"} },
		func(w *protocol.Workflow) {
			w.Roles = append(w.Roles, protocol.WorkflowRole{Role: "Plan", Focus: "", Kind: "plan"})
		},
		func(w *protocol.Workflow) { r := 9.0; w.Rounds = &r },
	} {
		w := mine
		w.Roles = append([]protocol.WorkflowRole(nil), mine.Roles...)
		bad(&w)
		if Save(machine, w) == nil {
			t.Errorf("saved %+v", w)
		}
	}
	if err := Delete(machine, "bugfix"); err != nil {
		t.Fatal(err)
	}
	if got, _ := Find(List(machine, floor), "bugfix"); got.Label != "Bug fix" {
		t.Fatal("the office's own came back after a delete")
	}
	if Delete(machine, "bugfix") == nil {
		t.Fatal("deleted twice")
	}
}

func TestDraft(t *testing.T) {
	hint, _ := Find(Builtins(), "film")
	ask := &smallmodel.Asker{Run: func(system, input, schema string) ([]byte, error) {
		if !strings.Contains(input, "Director (plan)") || !json.Valid([]byte(schema)) {
			t.Fatalf("asked %q", input)
		}
		return []byte(`{"mode":"team","why":"สองส่วน","roles":[{"role":"Director","focus":"Spine","kind":"plan"},{"role":"Animator","focus":"Shots","kind":"build"},{"role":"Narrator","focus":"Voice","kind":"build"},{"role":"Editor","focus":"Cut","kind":"lead"}]}`), nil
	}}
	p, err := Draft(context.Background(), ask, "ทำคลิปการ์ตูนพร้อมเสียงบรรยาย", hint)
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != "swarm" || p.Drafted == nil || len(p.Roles) != 4 || p.Roles[0].Prefer[0] != "claude" || p.Workflow != "film" {
		t.Fatalf("%+v", p)
	}
	bad := &smallmodel.Asker{Run: func(string, string, string) ([]byte, error) {
		return []byte(`{"mode":"solo","why":"","roles":[{"role":"Checker","focus":"","kind":"verify"}]}`), nil
	}}
	if _, err := Draft(context.Background(), bad, "x", hint); err == nil {
		t.Fatal("took a roster with only a verifier")
	}
	if _, err := Draft(context.Background(), nil, "x", hint); err != smallmodel.ErrUnavailable {
		t.Fatal(err)
	}
}

func TestDesign(t *testing.T) {
	current, _ := Find(Builtins(), "web-app")
	ask := &smallmodel.Asker{Run: func(system, input, schema string) ([]byte, error) {
		if !strings.Contains(input, "เอา code review ออก") || !strings.Contains(input, `"stage": "Grill me"`) || !json.Valid([]byte(schema)) || strings.Contains(input, "built-in") {
			t.Fatalf("asked %q", input)
		}
		return []byte(`{"why":"เอาขั้น review ออกแล้ว","name":"renamed","label":"Web app","about":"x","keywords":["web"],"shape":"stages","roles":[
{"stage":"Grill me","role":"Interviewer","focus":"Ask","kind":"plan","ask":true},
{"stage":"Build","role":"Developer","focus":"Build","kind":"build","prefer":["codex"]},
{"stage":"Check","role":"Tester","focus":"Test","kind":"verify"}]}`), nil
	}}
	w, why, err := Design(context.Background(), ask, "เอา code review ออก", &current)
	if err != nil || w.Name != "web-app" || why == "" || len(w.Roles) != 3 || !*w.Roles[0].Ask || w.Source != nil {
		t.Fatalf("%+v %q %v", w, why, err)
	}
	bad := &smallmodel.Asker{Run: func(string, string, string) ([]byte, error) {
		return []byte(`{"why":"","name":"x","label":"x","about":"","keywords":[],"shape":"stages","roles":[{"role":"C","focus":"","kind":"verify"}]}`), nil
	}}
	if _, _, err := Design(context.Background(), bad, "x", nil); err == nil {
		t.Fatal("took a workflow that starts with a check")
	}
}

func TestDiagram(t *testing.T) {
	w, _ := Find(Builtins(), "bugfix")
	w.Source = nil
	w.Layout = []protocol.WorkflowSpot{{Id: "role:debugger", X: 120, Y: 80}}
	yes := true
	w.Notes = []protocol.WorkflowNote{{Text: "Bugs\nZebra note.", X: 400, Y: 20, Title: &yes}}
	if why := Check(&w); why != "" {
		t.Fatal(why)
	}
	long := w
	long.Notes = []protocol.WorkflowNote{{Text: strings.Repeat("x", MaxNoteText+1)}}
	if Check(&long) == "" {
		t.Fatal("took a note too long")
	}
	many := w
	many.Layout = make([]protocol.WorkflowSpot, MaxSpots+1)
	if Check(&many) == "" {
		t.Fatal("took too many shapes")
	}
	// The model never sees the diagram, and the places come back as they were.
	ask := &smallmodel.Asker{Run: func(system, input, schema string) ([]byte, error) {
		if strings.Contains(input, "role:debugger") || strings.Contains(input, "Zebra note") {
			t.Fatalf("sent the diagram: %q", input)
		}
		return []byte(`{"why":"ok","name":"bugfix","label":"Bug fix","about":"x","keywords":["bug"],"shape":"solo","roles":[
{"role":"Debugger","focus":"Fix it","kind":"build"},{"role":"Verifier","focus":"Check it","kind":"verify"}]}`), nil
	}}
	got, _, err := Design(context.Background(), ask, "make it shorter", &w)
	if err != nil || len(got.Layout) != 1 || len(got.Notes) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}
