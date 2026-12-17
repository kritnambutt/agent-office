package learn

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/smallmodel"
)

func TestCasesKeepLessonsNewestFirst(t *testing.T) {
	c := Open(t.TempDir())
	wf := "verify"
	if _, err := c.Add(protocol.LearnCase{Kind: "verify-fail", Goal: "add login", Workflow: &wf, Report: "Tests were never run.\nThe form posts nothing."}); err != nil {
		t.Fatal(err)
	}
	k, _ := c.Add(protocol.LearnCase{Kind: "note", Goal: "", Report: "Always run go vet", Lesson: "Run go vet before saying done"})
	all := c.List()
	if len(all) != 2 || all[0].Id != k.Id {
		t.Fatalf("newest first: %+v", all)
	}
	if all[1].Lesson != "Tests were never run." {
		t.Fatalf("lesson from the report: %q", all[1].Lesson)
	}
	if got := c.Lessons("verify", 5); len(got) != 2 {
		t.Fatalf("a workflow's lessons and the notes: %v", got)
	}
	c.Update(k.Id, func(k *protocol.LearnCase) { d := true; k.Dismissed = &d })
	if got := c.Open(10); len(got) != 1 {
		t.Fatalf("dismissed cases aren't open: %v", got)
	}
}

func TestSkillVersionsTrialUndoAndKeep(t *testing.T) {
	dir := t.TempDir()
	s := Skills{Data: dir}
	live := filepath.Join(dir, "custom", "skills", "deploy", "SKILL.md")
	os.MkdirAll(filepath.Dir(live), 0o700)
	os.WriteFile(live, []byte("---\nname: deploy\ndescription: ship it\n---\nRun make.\n"), 0o600)

	n, err := s.Propose("deploy", "---\nname: deploy\ndescription: ship it\n---\nRun make check, then make.\n", "the office", "check first")
	if err != nil || n != 2 {
		t.Fatalf("propose: %d %v", n, err)
	}
	if err := s.Use("deploy", 2, "trial"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(live); !strings.Contains(string(b), "make check") {
		t.Fatalf("trial is live: %s", b)
	}
	if err := s.Use("deploy", 1, "live"); err != nil { // undo
		t.Fatal(err)
	}
	vs := s.Versions("deploy")
	if vs[0].Status != "candidate" || vs[1].Status != "live" {
		t.Fatalf("undo leaves the rewrite a candidate: %+v", vs)
	}
	if b, _ := os.ReadFile(live); strings.Contains(string(b), "make check") {
		t.Fatalf("undo put the old text back: %s", b)
	}
	s.Use("deploy", 2, "live")
	if vs := s.Versions("deploy"); vs[0].Status != "live" || vs[1].Status != "old" {
		t.Fatalf("keep: %+v", vs)
	}
}

func TestBuiltinSkillIsOverriddenNotChanged(t *testing.T) {
	dir := t.TempDir()
	s := Skills{Data: dir, Builtins: true}
	text, from, err := s.Live("team-board")
	if err != nil || from != "built-in" {
		t.Fatalf("live built-in: %q %v", from, err)
	}
	n, err := s.Propose("team-board", text+"\nOne more rule.\n", "you", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Use("team-board", n, "live"); err != nil {
		t.Fatal(err)
	}
	if _, from, _ := s.Live("team-board"); from != "machine" {
		t.Fatalf("the rewrite is the machine's now: %s", from)
	}
	found := false
	for _, k := range s.List() {
		if k.Name == "team-board" {
			found = len(k.Versions) == 2
		}
	}
	if !found {
		t.Fatal("listed with its versions")
	}
}

func fake(answer func(system, input string) any) *smallmodel.Asker {
	return &smallmodel.Asker{Run: func(system, input, schema string) ([]byte, error) {
		return json.Marshal(answer(system, input))
	}}
}

func TestReviseKeepsFrontmatterAndRefusesBloat(t *testing.T) {
	live := "---\nname: deploy\ndescription: ship it\n---\nRun make.\n"
	cases := []protocol.LearnCase{{Goal: "ship", Lesson: "Run the checks first", Report: "broke main"}}
	ask := fake(func(_, input string) any {
		if !strings.Contains(input, "Run the checks first") {
			t.Errorf("the cases go to the model: %s", input)
		}
		return map[string]any{"changed": true, "skill": "Run make check, then make.", "note": "checks first"}
	})
	text, note, changed, err := Revise(context.Background(), ask, "deploy", live, cases)
	if err != nil || !changed || note != "checks first" {
		t.Fatalf("%v %v %q", err, changed, note)
	}
	if !strings.HasPrefix(text, "---\nname: deploy\ndescription: ship it\n---\n") || !strings.Contains(text, "make check") {
		t.Fatalf("frontmatter kept: %q", text)
	}
	same := fake(func(_, _ string) any { return map[string]any{"changed": false, "skill": live, "note": ""} })
	if _, _, changed, _ := Revise(context.Background(), same, "deploy", live, cases); changed {
		t.Fatal("unchanged")
	}
	bloat := fake(func(_, _ string) any {
		return map[string]any{"changed": true, "skill": strings.Repeat("x", 9000), "note": ""}
	})
	if _, _, _, err := Revise(context.Background(), bloat, "deploy", live, cases); err == nil {
		t.Fatal("a rewrite far longer than the skill is refused")
	}
}

func TestJudgeCountsBothOrders(t *testing.T) {
	cases := make([]protocol.LearnCase, 4)
	for i := range cases {
		cases[i] = protocol.LearnCase{Goal: "g", Lesson: "l"}
	}
	// The judge always prefers the text that says "checks", wherever it is.
	ask := fake(func(_, input string) any {
		a := input[strings.Index(input, "Version A"):strings.Index(input, "Version B")]
		if strings.Contains(a, "checks") {
			return map[string]any{"better": "A", "why": "it runs checks"}
		}
		return map[string]any{"better": "B", "why": "it runs checks"}
	})
	e, err := Judge(context.Background(), ask, "old", "with checks", cases, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if e.Wins != 4 || e.Losses != 0 || e.Verdict != "better" || e.Cases != 4 {
		t.Fatalf("%+v", e)
	}
	// A judge that always says A is a coin, not a verdict.
	biased := fake(func(_, _ string) any { return map[string]any{"better": "A", "why": ""} })
	if e, _ := Judge(context.Background(), biased, "old", "new", cases, time.Unix(0, 0)); e.Verdict != "same" {
		t.Fatalf("a side-biased judge evens out: %+v", e)
	}
}

func TestLesson(t *testing.T) {
	ask := fake(func(_, _ string) any { return map[string]any{"lesson": "  Run the tests\nbefore saying done. "} })
	l, err := Lesson(context.Background(), ask, protocol.LearnCase{Goal: "g", Report: "r"})
	if err != nil || l != "Run the tests before saying done." {
		t.Fatalf("%q %v", l, err)
	}
}
