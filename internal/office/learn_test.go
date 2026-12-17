package office

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/smallmodel"
)

func TestLearningKeepsNotesAndRewritesASkillWhenItsBetter(t *testing.T) {
	o, srv := building(t)
	old := askerOf
	t.Cleanup(func() { askerOf = old })
	askerOf = func(*Office) *smallmodel.Asker {
		return &smallmodel.Asker{Run: func(system, input, schema string) ([]byte, error) {
			switch {
			case strings.Contains(schema, `"changed"`):
				return json.Marshal(map[string]any{"changed": true, "skill": "---\nname: team-board\ndescription: x\n---\nPost on the board, and run the tests before you hand off.\n", "note": "tests before handoff"})
			case strings.Contains(schema, `"better"`):
				a := input[strings.Index(input, "Version A"):strings.Index(input, "Version B")]
				if strings.Contains(a, "run the tests") {
					return json.Marshal(map[string]any{"better": "A", "why": "tests"})
				}
				return json.Marshal(map[string]any{"better": "B", "why": "tests"})
			}
			return json.Marshal(map[string]any{"lesson": "Run the tests."})
		}}
	}
	ada := enter(t, srv, "name=ada&floor=alpha")
	ada.next("welcome")

	ada.send(`{"t":"learn.note","floor":"alpha","text":"Run the tests before you hand off."}`)
	state := ada.next("learn.state")["state"].(map[string]any)
	if cases := state["cases"].([]any); len(cases) != 1 {
		t.Fatalf("note kept: %v", state)
	}
	o.mu.Lock()
	f := o.floors[0]
	o.mu.Unlock()
	if g := o.guidanceFor(f, nil); !strings.Contains(g, "Run the tests before you hand off.") {
		t.Fatalf("the lesson goes into briefs: %q", g)
	}

	ada.send(`{"t":"learn.revise","floor":"alpha","scope":"machine","skill":"team-board","mode":"eval"}`)
	for {
		s := ada.next("learn.state")["state"].(map[string]any)
		if s["busy"] != nil {
			continue
		}
		for _, k := range s["machine"].([]any) {
			m := k.(map[string]any)
			if m["name"] != "team-board" || len(m["versions"].([]any)) == 0 {
				continue
			}
			v := m["versions"].([]any)[0].(map[string]any)
			if v["status"] != "live" || v["eval"].(map[string]any)["verdict"] != "better" || m["from"] != "machine" {
				t.Fatalf("the better rewrite is live: %v", m)
			}
			return
		}
	}
}
