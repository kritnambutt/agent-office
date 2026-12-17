package office

// ⚙️ Settings' rules, skills and MCP servers (internal/custom): what every session gets on top of
// the project, the machine's and the floor you're on. Only the Go office has them; the Node one
// answers both messages with a toast.

import (
	"github.com/kritnambutt/agent-office/internal/custom"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{
		"custom.get": customGet,
		"custom.set": customSet,
	})
}

func (o *Office) customState(c *Client) protocol.CustomState {
	state := protocol.CustomState{Machine: custom.Scope(custom.Dir(o.cfg.DataDir)), Builtin: custom.Builtins()}
	if f := o.floorOf(c); f != nil {
		scope := custom.Scope(custom.Dir(f.def.dataDir()))
		state.Floor = &scope
	}
	return state
}

func customGet(o *Office, c *Client, _ Msg) {
	o.sendTo(c, protocol.CustomMsg{T: "custom", State: o.customState(c)})
}

func customSet(o *Office, c *Client, msg Msg) {
	if !c.admin {
		o.warn(c, "Only admins can change what every session gets")
		return
	}
	dir := custom.Dir(o.cfg.DataDir)
	where := "every floor"
	switch msg["scope"] {
	case "machine":
	case "floor":
		f := o.floorOf(c)
		if f == nil {
			return
		}
		dir, where = custom.Dir(f.def.dataDir()), f.def.Name
	default:
		return
	}
	changed := ""
	if rules, ok := msg["rules"].(string); ok {
		if err := custom.SetRules(dir, rules); err != nil {
			o.warn(c, err.Error())
			return
		}
		changed = "rules"
	}
	if mcp, ok := msg["mcp"].(string); ok {
		if err := custom.SetMCP(dir, mcp); err != nil {
			o.warn(c, err.Error())
			return
		}
		changed = "MCP servers"
	}
	if changed == "" {
		return
	}
	o.sendTo(c, protocol.CustomMsg{T: "custom", State: o.customState(c)})
	o.toastAll("🧩 "+c.peer.Name+" changed the "+changed+" for "+where+": new sessions get them", "info")
}
