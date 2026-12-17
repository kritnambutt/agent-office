package office

// Inviting, listing and revoking people from ⚙️ Settings (src/server/ws/handlers/accounts.ts).
// Admins only: an admin account, or the shared password.

import (
	"log"

	"github.com/kritnambutt/agent-office/internal/accounts"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{
		"accounts.get":    accountsGet,
		"accounts.invite": accountsInvite,
		"accounts.cancel": accountsCancel,
		"accounts.revoke": accountsRevoke,
		"accounts.role":   accountsRole,
		"accounts.shared": accountsShared,
	})
}

// mayManage says whether c may manage accounts; if not, they're told so.
func (o *Office) mayManage(c *Client) bool {
	if o.meOf(c.accountID).Admin {
		return true
	}
	o.warn(c, "Only admins can manage accounts")
	return false
}

func roleOf(v any) string {
	if v == accounts.RoleAdmin {
		return accounts.RoleAdmin
	}
	return accounts.RoleMember
}

func accountsGet(o *Office, c *Client, _ Msg) {
	if !o.mayManage(c) {
		return
	}
	o.sendTo(c, accountsMsg{"accounts", o.http.Accounts.State(o.onlineAccounts())})
}

func accountsInvite(o *Office, c *Client, msg Msg) {
	if !o.mayManage(c) {
		return
	}
	name, _ := msg["name"].(string)
	v, wrong := o.http.Accounts.MakeInvite(c.peer.Name, roleOf(msg["role"]), name)
	if wrong != "" {
		o.sendTo(c, protocol.AccountsInvitedMsg{T: "accounts.invited", Error: &wrong})
		return
	}
	invite := protocol.AccountInvite{
		Id: v.ID, Token: v.Token, Role: protocol.AccountRole(v.Role),
		CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt, ExpiresAt: v.ExpiresAt,
	}
	if v.Name != "" {
		invite.Name = &v.Name
	}
	o.sendTo(c, protocol.AccountsInvitedMsg{T: "accounts.invited", Invite: &invite})
	o.accountsChanged()
}

func accountsCancel(o *Office, c *Client, msg Msg) {
	if !o.mayManage(c) {
		return
	}
	if o.http.Accounts.Cancel(str(msg["inviteId"], 32)) {
		o.accountsChanged()
	}
}

func accountsRevoke(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if !o.mayManage(c) {
		return
	}
	id := str(msg["accountId"], 32)
	if id == c.accountID {
		o.warn(c, "You can't revoke your own account")
		return
	}
	a := o.http.Accounts.Revoke(id)
	if a == nil {
		return
	}
	log.Printf("  %s revoked %s's account", who, a.Name)
	o.toastAll(who+" revoked "+a.Name+"'s account", "info")
	o.accountsChanged() // signs them out everywhere
	// Their Claude and GitHub sign-ins go with the account.
	o.signins.Forget(a.ID)
}

func accountsRole(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if !o.mayManage(c) {
		return
	}
	id := str(msg["accountId"], 32)
	if id == c.accountID {
		o.warn(c, "You can't change your own role")
		return
	}
	a := o.http.Accounts.SetRole(id, roleOf(msg["role"]))
	if a == nil {
		return
	}
	if a.Role == accounts.RoleAdmin {
		o.toastAll(who+" made "+a.Name+" an admin", "info")
	} else {
		o.toastAll(a.Name+" is no longer an admin", "info")
	}
	o.accountsChanged()
	// Only admins may use the office's own sign-ins: a demoted one is back on their own.
	o.lookSignins(a.ID)
}

func accountsShared(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if !o.mayManage(c) {
		return
	}
	on := msg["on"] == true
	if on == o.http.Accounts.SharedPassword() {
		return
	}
	// Only someone who can still get in without it may switch it off.
	if !on && c.accountID == "" {
		o.warn(c, "Sign in with an admin account of your own first, or nobody could get back in")
		return
	}
	o.http.Accounts.SetSharedPassword(on)
	if on {
		log.Printf("  %s switched the shared office password on", who)
		o.toastAll(who+" switched the shared office password back on", "info")
	} else {
		log.Printf("  %s switched the shared office password off", who)
		o.toastAll("🔑 "+who+" switched off the shared office password — everyone signs in with their own account now", "info")
	}
	o.accountsChanged() // signs out whoever came in with it
}
