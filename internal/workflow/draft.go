package workflow

// Draft: when no saved workflow fits, a small model reads the goal and writes a roster for it
// (a film needs a director, a web app a backend…), within the same limits as a saved workflow.

import (
	"context"
	"errors"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/smallmodel"
)

const draftSchema = `{"type":"object","properties":{
"mode":{"type":"string","enum":["solo","team","swarm"]},
"why":{"type":"string"},
"roles":{"type":"array","minItems":1,"maxItems":10,"items":{"type":"object","properties":{
"role":{"type":"string"},"focus":{"type":"string"},"kind":{"type":"string","enum":["plan","build","lead","verify"]}},
"required":["role","focus","kind"],"additionalProperties":false}}},
"required":["mode","why","roles"],"additionalProperties":false}`

const draftSystem = `You staff a software or creative project for a team of AI coding agents.
Read the goal and decide:
- solo: one agent carries it all when the work is one continuous thread (a bug, a refactor, a long edit) where handing over would lose context;
- team: plan, then one or two builders, then a lead, for a job with a couple of separate pieces;
- swarm: plan, three or more builders in parallel, then a lead, for a job that splits into pieces that don't need each other.
Name roles for this kind of work (a film gets a Director and a Writer; a web app gets Backend and Frontend). Order the roles plan, build, lead, verify.
Add one verify role when the result can be checked (tests to run, an app to try, claims to check). Keep focus lines short and concrete.
Write "why" as one or two plain sentences for the person who asked, in the language of the goal.`

// Draft asks the small model for a roster for goal. hint is the saved workflow Choose picked,
// offered as a starting point.
func Draft(ctx context.Context, ask *smallmodel.Asker, goal string, hint protocol.Workflow) (protocol.WorkflowPick, error) {
	var out struct {
		Mode  protocol.ProjectMode    `json:"mode"`
		Why   string                  `json:"why"`
		Roles []protocol.WorkflowRole `json:"roles"`
	}
	var b strings.Builder
	b.WriteString("Goal:\n" + goal + "\n\nThe closest saved workflow is " + hint.Label + ": " + hint.About + "\nIts roles:")
	for _, r := range hint.Roles {
		b.WriteString("\n- " + r.Role + " (" + string(r.Kind) + "): " + r.Focus)
	}
	if err := ask.Ask(ctx, draftSystem, b.String(), draftSchema, &out); err != nil {
		return protocol.WorkflowPick{}, err
	}
	w := protocol.Workflow{Name: "drafted", Label: "Drafted", Shape: out.Mode, Roles: out.Roles}
	if why := Check(&w); why != "" {
		return protocol.WorkflowPick{}, errors.New("the drafted roster didn't fit: " + why)
	}
	// Each drafted role prefers what the hint's role of the same kind did.
	for i := range w.Roles {
		for _, h := range hint.Roles {
			if h.Kind == w.Roles[i].Kind {
				w.Roles[i].Prefer = h.Prefer
				break
			}
		}
	}
	roles, builders := w.Roles, 0
	for _, r := range roles {
		if r.Kind == protocol.RoleKindBuild {
			builders++
		}
	}
	if builders > MaxBuilders {
		return protocol.WorkflowPick{}, errors.New("the drafted roster has too many builders")
	}
	rounds := 2.0
	if hint.Rounds != nil {
		rounds = *hint.Rounds
	}
	t := true
	return protocol.WorkflowPick{Workflow: hint.Name, Mode: Fit(out.Mode, roles), Roles: roles, Rounds: rounds, Why: strings.TrimSpace(out.Why), Drafted: &t}, nil
}
