package office

// Who the people in the office are signed in as, and telling them when that changes
// (src/server/office/people.ts).

import (
	"github.com/coder/websocket"
	"github.com/kritnambutt/agent-office/internal/accounts"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// signedOut is the close code for a session that stopped counting: the account was revoked, or the
// shared password switched off.
const signedOut websocket.StatusCode = 4001

// meOf is who a connection is: its account's current name and role, or an admin guest on the shared password.
func (o *Office) meOf(accountID string) protocol.Me {
	m := o.http.MeOf(accountID)
	me := protocol.Me{Admin: m.Admin}
	if m.Account != nil {
		me.Account = &protocol.MeAccount{Name: m.Account.Name, Role: protocol.AccountRole(m.Account.Role)}
	}
	return me
}

// stillIn says whether c is still signed in: the account wasn't revoked, and the shared password wasn't switched off.
func (o *Office) stillIn(c *Client) bool {
	if c.accountID != "" {
		return o.http.Accounts.Get(c.accountID) != nil
	}
	return o.http.Accounts.SharedPassword()
}

func (o *Office) signOut(c *Client) {
	c.out = true
	c.close(signedOut, "Signed out")
}

func (o *Office) onlineAccounts() map[string]bool {
	online := map[string]bool{}
	for _, c := range o.clients {
		if c.accountID != "" {
			online[c.accountID] = true
		}
	}
	return online
}

type accountsMsg struct {
	T     string         `json:"t"`
	State accounts.State `json:"state"`
}

type meMsg struct {
	T  string      `json:"t"`
	Me protocol.Me `json:"me"`
}

// accountsChanged tells each admin what the accounts are now, and everyone whether they're (still) an admin.
func (o *Office) accountsChanged() {
	var state *accounts.State
	for _, c := range o.clients {
		if c.out {
			continue
		}
		if !o.stillIn(c) {
			o.signOut(c)
			continue
		}
		me := o.meOf(c.accountID)
		if me.Admin != c.admin {
			c.admin = me.Admin
			o.sendTo(c, meMsg{"me", me})
		}
		if me.Admin {
			if state == nil {
				s := o.http.Accounts.State(o.onlineAccounts())
				state = &s
			}
			o.sendTo(c, accountsMsg{"accounts", *state})
		}
	}
}
