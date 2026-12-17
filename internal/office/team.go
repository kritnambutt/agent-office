package office

// Who may SSH-tunnel into an office deployed with deploy/aws.sh or deploy/azure.sh
// (src/server/ws/handlers/team.ts). internal/team runs the helper, which takes a moment: never
// with the office locked.

import "github.com/kritnambutt/agent-office/internal/protocol"

func init() {
	handle(map[string]handler{
		"team.get": func(o *Office, c *Client, _ Msg) {
			go func() {
				s := o.teamState()
				o.mu.Lock()
				defer o.mu.Unlock()
				o.sendTo(c, protocol.TeamMsg{T: "team", State: s})
			}()
		},
		"team.invite": teamInvite,
		"team.remove": teamRemove,
	})
}

func (o *Office) teamState() protocol.TeamState {
	s := o.team.State()
	if o.cfg.DeployScript != "" {
		d := o.cfg.DeployScript
		s.Deploy = &d
	}
	return s
}

// teamChanged tells everyone who's on the team now.
func (o *Office) teamChanged() {
	s := o.teamState()
	o.mu.Lock()
	defer o.mu.Unlock()
	o.broadcast(protocol.TeamMsg{T: "team", State: s}, "", false)
}

func teamInvite(o *Office, c *Client, msg Msg) {
	who, user := c.peer.Name, str(msg["github"], 64)
	go func() {
		name, keys, err := o.team.Invite(user)
		o.mu.Lock()
		r := protocol.TeamInvitedMsg{T: "team.invited", Github: user}
		if err != "" {
			r.Error = &err
		} else {
			r.Name, r.Keys = &name, &keys
		}
		o.sendTo(c, r)
		if err != "" {
			o.mu.Unlock()
			return
		}
		o.toastAll(who+" invited "+name+" to the office", "info")
		o.mu.Unlock()
		o.teamChanged()
	}()
}

func teamRemove(o *Office, c *Client, msg Msg) {
	who, name := c.peer.Name, str(msg["name"], 64)
	go func() {
		err := o.team.Remove(name)
		o.mu.Lock()
		if err != "" {
			o.warn(c, err)
			o.mu.Unlock()
			return
		}
		o.toastAll(who+" removed "+name+"'s access", "info")
		o.mu.Unlock()
		o.teamChanged()
	}()
}
