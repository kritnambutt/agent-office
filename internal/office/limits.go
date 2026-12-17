package office

// The Claude plan limits under the workers (src/server/office/services.ts and
// ws/handlers/usage.ts): the office's own sign-in's, or, for someone on an account with a Claude
// sign-in of its own, theirs.

import (
	"github.com/kritnambutt/agent-office/internal/limits"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/providers"
	"github.com/kritnambutt/agent-office/internal/signins"
	"github.com/kritnambutt/agent-office/internal/workers"
)

func init() {
	handle(map[string]handler{"limits.refresh": func(o *Office, c *Client, _ Msg) { o.limitsOf(c).Refresh() }})
}

type accountLimits struct {
	key    string
	reader *limits.Reader
}

type limitsMsg struct {
	T     string              `json:"t"`
	State protocol.PlanLimits `json:"state"`
}

// claudeBin is the claude the office's Claude workers run.
func (o *Office) claudeBin() string {
	if providers.Configured(o.cfg.AgentCmd) == "claude" {
		return workers.Resolve(o.cfg.AgentCmd)
	}
	return workers.Resolve("claude")
}

func (o *Office) openLimits() {
	o.accountLimits = map[string]*accountLimits{}
	o.limits = limits.New(o.claudeBin(), workers.ChildEnv(), func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		for _, c := range o.clients {
			if o.limitsOf(c) == o.limits {
				return true
			}
		}
		return false
	}, func(state protocol.PlanLimits) {
		o.mu.Lock()
		defer o.mu.Unlock()
		for _, c := range o.clients {
			if o.limitsOf(c) == o.limits {
				o.sendTo(c, limitsMsg{"limits", state})
			}
		}
	})
}

// limitsOf is whose plan c sees: their own, on an account with its own Claude sign-in; else the
// office's. o.mu is held.
func (o *Office) limitsOf(c *Client) *limits.Reader {
	id := c.accountID
	if id == "" {
		return o.limits
	}
	key := o.signins.ClaudeKey(id)
	if key == "" {
		return o.limits
	}
	a := o.accountLimits[id]
	if a == nil || a.key != key {
		if a != nil {
			a.reader.Close()
		}
		env := signins.Environ(o.signins.Apply(id, officeEnv(), nil, signins.Claude))
		a = &accountLimits{key: key}
		a.reader = limits.New(o.claudeBin(), env, func() bool {
			o.mu.Lock()
			defer o.mu.Unlock()
			for _, other := range o.clients {
				if other.accountID == id {
					return true
				}
			}
			return false
		}, func(state protocol.PlanLimits) {
			o.mu.Lock()
			defer o.mu.Unlock()
			for _, other := range o.clients {
				if other.accountID == id {
					o.sendTo(other, limitsMsg{"limits", state})
				}
			}
		})
		o.accountLimits[id] = a
	}
	return a.reader
}

func (o *Office) closeLimits() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.limits.Close()
	for _, a := range o.accountLimits {
		a.reader.Close()
	}
}
