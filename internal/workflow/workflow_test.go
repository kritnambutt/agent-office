package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/smallmodel"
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
		{"Build a booking website with a calendar page, an admin dashboard and a REST API", "web-app", "swarm"},
		{"ทำหนังสั้น 1 นาทีเรื่องแมวหาบ้าน", "film", "swarm"},
		{"ทำการ์ตูน stickman 3 ฉาก", "animation", "swarm"},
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
	p := Choose("Build a web app:\n- login\n- feed\n- profile\n- search\n- chat", list)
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
