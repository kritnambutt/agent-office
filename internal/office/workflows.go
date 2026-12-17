package office

// Workflows (internal/workflow): the ways of working a project can follow. Anyone on a floor can
// list them and ask which fits a goal; admins write their own, for the machine or the floor.

import (
	"context"
	"encoding/json"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/smallmodel"
	"github.com/kritnambutt/agent-office/internal/workers"
	"github.com/kritnambutt/agent-office/internal/workflow"
)

func init() {
	handle(map[string]handler{
		"workflow.list":    workflowMsg,
		"workflow.suggest": workflowMsg,
		"workflow.save":    workflowMsg,
		"workflow.delete":  workflowMsg,
	})
}

// askerOf is who the office asks for a drafted roster (a small model through claude); tests
// replace it.
var askerOf = func(o *Office) *smallmodel.Asker {
	return &smallmodel.Asker{Claude: o.claudeBin(), Env: workers.ChildEnv()}
}

// workflows is every workflow floor f can use.
func (o *Office) workflows(f *Floor) []protocol.Workflow {
	return workflow.List(o.cfg.DataDir, f.def.dataDir())
}

// workflowGuidance is what the named workflow tells every worker, if f has it.
func (o *Office) workflowGuidance(f *Floor, name *string) string {
	if name == nil {
		return ""
	}
	if w, ok := workflow.Find(o.workflows(f), *name); ok && w.Guidance != nil {
		return *w.Guidance
	}
	return ""
}

func workflowMsg(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	if f == nil || f.id != msg["floor"] {
		o.warn(c, "Choose the current project floor first.")
		return
	}
	fail := func(why string) {
		o.sendTo(c, protocol.WorkflowErrorMsg{T: "workflow.error", Floor: f.id, Error: why})
	}
	list := func() {
		o.sendTo(c, protocol.ServerWorkflowListMsg{T: "workflow.list", Floor: f.id, Workflows: o.workflows(f)})
	}
	switch msg["t"] {
	case "workflow.list":
		list()
	case "workflow.suggest":
		goal, _ := msg["goal"].(string)
		if goal == "" || len(goal) > 20000 {
			fail("Write the goal first.")
			return
		}
		all := o.workflows(f)
		pick := workflow.Choose(goal, all)
		reply := func(p protocol.WorkflowPick) {
			o.sendTo(c, protocol.ServerWorkflowSuggestMsg{T: "workflow.suggest", Floor: f.id, Goal: goal, Pick: p})
		}
		if draft, _ := msg["draft"].(bool); !draft {
			reply(pick)
			return
		}
		hint, _ := workflow.Find(all, pick.Workflow)
		ask := askerOf(o)
		go func() {
			drafted, err := workflow.Draft(context.Background(), ask, goal, hint)
			if err != nil {
				pick.Why += " (Couldn't draft a roster just now, so this is the saved workflow.)"
				reply(pick)
				return
			}
			reply(drafted)
		}()
	case "workflow.save", "workflow.delete":
		if !c.admin {
			fail("Only admins can change the workflows.")
			return
		}
		dir := o.cfg.DataDir
		if msg["scope"] == "floor" {
			dir = f.def.dataDir()
		} else if msg["scope"] != "machine" {
			return
		}
		var err error
		if msg["t"] == "workflow.save" {
			var w protocol.Workflow
			raw, _ := json.Marshal(msg["workflow"])
			if json.Unmarshal(raw, &w) != nil {
				fail("That isn't a workflow.")
				return
			}
			err = workflow.Save(dir, w)
		} else {
			name, _ := msg["name"].(string)
			err = workflow.Delete(dir, name)
		}
		if err != nil {
			fail(err.Error())
			return
		}
		list()
	}
}
