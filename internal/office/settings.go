package office

// ⚙️ Settings (src/server/ws/handlers/settings.ts): so far the office's prompts and the worker
// everyone starts on (internal/prompts). The rest of Settings answers as a new office has it
// (later.go) until its part is ported.

import (
	"path/filepath"

	"github.com/kritnambutt/agent-office/internal/prompts"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

func init() {
	handle(map[string]handler{
		"prompts.set":   promptsSet,
		"prompts.agent": promptsAgent,
	})
}

// openPrompts opens the office's prompts. They change only in a handler, under o.mu, so each
// change goes out to everyone at once.
func (o *Office) openPrompts() {
	configured := configuredProvider(o.cfg.AgentCmd)
	o.prompts = prompts.Open(o.cfg.DataDir, agentProviders(configured), configured, func(state prompts.State) {
		o.broadcast(struct {
			T     string        `json:"t"`
			State prompts.State `json:"state"`
		}{"prompts", state}, "", false)
	})
}

func promptsSet(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if !c.admin {
		o.warn(c, "Only admins can change the office’s prompts")
		return
	}
	id, ok := msg["id"].(string)
	if _, known := shared.Prompts[id]; !ok || !known {
		return
	}
	var text *string
	switch t := msg["text"].(type) {
	case nil:
		if _, has := msg["text"]; !has {
			return
		}
	case string:
		cut := str(t, shared.PromptMax+1)
		text = &cut
	default:
		return
	}
	_, custom := o.prompts.State().Custom[id]
	if err := o.prompts.SetPrompt(id, text, who); err != "" {
		o.warn(c, err)
		return
	}
	_, now := o.prompts.State().Custom[id]
	label := shared.Prompts[id].Label
	if now {
		o.toastAll("📝 "+who+" rewrote the “"+label+"” prompt", "info")
	} else if custom {
		o.toastAll("📝 "+who+" put the default “"+label+"” prompt back", "info")
	}
}

func promptsAgent(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if !c.admin {
		o.warn(c, "Only admins can pick the office’s default worker")
		return
	}
	raw, has := msg["choice"]
	if !has {
		return
	}
	var choice *protocol.AgentChoice
	if raw != nil {
		ch, ok := raw.(map[string]any)
		if !ok {
			return
		}
		provider, _ := ch["provider"].(string)
		choice = &protocol.AgentChoice{Provider: protocol.AgentProvider(provider)}
		if m, has := ch["model"]; has && m != "" {
			model := str(m, 257) // OPEN_CODE_MODEL_MAX + 1
			choice.Model = &model
		}
		// An empty or null effort is none; anything else not an effort is refused.
		if e := ch["effort"]; e != nil && e != "" {
			effort, ok := e.(string)
			if !ok {
				effort = "?"
			}
			ae := protocol.AgentEffort(effort)
			choice.Effort = &ae
		}
	}
	if err := o.prompts.SetAgent(choice, who); err != "" {
		o.warn(c, err)
		return
	}
	if choice != nil {
		o.toastAll("🤖 "+who+" set the office’s default worker", "info")
	} else {
		o.toastAll("🤖 "+who+" put the office’s default worker back to "+filepath.Base(o.cfg.AgentCmd), "info")
	}
}
