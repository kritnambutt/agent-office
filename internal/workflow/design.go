package workflow

// Design: the person says what kind of job a workflow is for, or what to change in the one open,
// and a model writes the workflow (stages and all) for them to read, change and save. Nothing is
// saved here.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/smallmodel"
)

const designSchema = `{"type":"object","properties":{
"why":{"type":"string"},
"name":{"type":"string"},"label":{"type":"string"},"about":{"type":"string"},
"keywords":{"type":"array","items":{"type":"string"},"maxItems":40},
"shape":{"type":"string","enum":["stages","solo","team","swarm"]},
"rounds":{"type":"integer","minimum":1,"maximum":5},
"guidance":{"type":"string"},
"roles":{"type":"array","minItems":1,"maxItems":12,"items":{"type":"object","properties":{
"stage":{"type":"string"},"role":{"type":"string"},"focus":{"type":"string"},
"kind":{"type":"string","enum":["plan","build","lead","verify"]},
"ask":{"type":"boolean"},"approve":{"type":"boolean"},"back":{"type":"string"},
"prefer":{"type":"array","items":{"type":"string","enum":["claude","codex","gemini","opencode","antigravity"]}}},
"required":["role","focus","kind"],"additionalProperties":false}}},
"required":["why","name","label","about","keywords","shape","roles"],"additionalProperties":false}`

const designSystem = `You design workflows for a desktop app that runs teams of AI coding agents (Claude Code, Codex, Gemini, OpenCode, Antigravity) on a person's machine. Each role is one agent with a terminal, working in its own git worktree, who hands off a short report when done.
Prefer shape "stages": the roles run stage by stage in the order listed. Roles next to each other with the same "stage" work at the same time (at most 4). Each stage starts from the previous stage's work and reads every earlier handoff.
- kind "plan" works something out (requirements, a spec, a plan, a story, a storyboard); "build" makes things; "lead" brings parallel parts together; "verify" is a check stage: it checks the stage of work before it and answers PASS or FAIL, and FAIL sends that stage back. A check stage holds only verify roles; the first stage is never a check.
- "ask": true makes the role interview the person in its terminal before handing off (a "grill me" for requirements, or working out a story together).
- "approve": true makes the run wait after that stage until the person approves it or sends it back with notes. Use it where the person should decide (a spec, a storyboard, a previz), not everywhere.
- "back" (on a check role, or a role with "approve") names the earlier stage of work a NO goes back to, like a flowchart's NO arrow: "the client doesn't approve the concept" goes back to brainstorming. Every stage from there on runs again. Left out, a check goes back to the stage before it and an approval to its own stage.
- Every stage keeps what it makes in files in the project (docs/, assets/, renders/…) so later stages can open them; say where in the focus.
- At most 12 roles. Role and stage names up to 40 characters, focus up to 240, label up to 60, about up to 300, guidance up to 2000.
- name: lower-case letters, digits and dashes. keywords: words in a goal that point to this kind of job, in English and in the person's language.
- prefer: the CLIs that suit the role best, in order (claude for interviews, specs and reviews; codex for building and checking code; gemini for images and research).
When you are given a current workflow, change only what the person asks and keep the rest as it is, including its name.
Write labels, focus lines, guidance and "why" in the language the person wrote in. "why" is one or two plain sentences on what you made or changed.`

// Design asks a model for the workflow ask describes, or for current changed as ask says.
func Design(ctx context.Context, ask *smallmodel.Asker, request string, current *protocol.Workflow) (protocol.Workflow, string, error) {
	var b strings.Builder
	b.WriteString("The person asks:\n" + request + "\n")
	if current != nil {
		w := *current
		w.Source, w.Layout, w.Notes = nil, nil, nil
		raw, _ := json.MarshalIndent(w, "", "  ")
		b.WriteString("\nThe current workflow, to change as they ask:\n" + string(raw) + "\n")
	}
	var out struct {
		protocol.Workflow
		Why string `json:"why"`
	}
	if err := ask.Ask(ctx, designSystem, b.String(), designSchema, &out); err != nil {
		return protocol.Workflow{}, "", err
	}
	w := out.Workflow
	if current != nil && ValidName(current.Name) {
		w.Name = current.Name
	}
	if current != nil {
		// The diagram stays as the person drew it: the editor places what the model added.
		w.Layout, w.Notes = current.Layout, current.Notes
	}
	if !ValidName(w.Name) {
		w.Name = "my-workflow"
	}
	if why := Check(&w); why != "" {
		return protocol.Workflow{}, "", errors.New("the workflow it wrote didn't fit: " + why)
	}
	return w, strings.TrimSpace(out.Why), nil
}
