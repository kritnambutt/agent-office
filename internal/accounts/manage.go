package accounts

// Managing the accounts: from ⚙️ Settings' accounts window (admins) and `agent-office accounts`.

// ByName is the account with this name, in any case.
func (a *Accounts) ByName(name string) *Account {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	return a.byName(name)
}

// UnreadableFile is the accounts file when it's there but broken (nothing is saved over it), else "".
func (a *Accounts) UnreadableFile() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.unreadable {
		return a.file
	}
	return ""
}

// Cancel takes back an open invite; whether there was one.
func (a *Accounts) Cancel(inviteID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	for i, v := range a.data.Invites {
		if v.ID == inviteID {
			a.data.Invites = append(a.data.Invites[:i:i], a.data.Invites[i+1:]...)
			a.save()
			return true
		}
	}
	return false
}

// Revoke deletes an account, which is signed out on its next request; nil when there's none.
func (a *Accounts) Revoke(id string) *Account {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	for i, acc := range a.data.Accounts {
		if acc.ID == id {
			a.data.Accounts = append(a.data.Accounts[:i:i], a.data.Accounts[i+1:]...)
			a.save()
			return &acc
		}
	}
	return nil
}

// SetRole makes an account an admin or a member; nil when there's none.
func (a *Accounts) SetRole(id, role string) *Account {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	if role != RoleAdmin {
		role = RoleMember
	}
	for i := range a.data.Accounts {
		if a.data.Accounts[i].ID == id {
			a.data.Accounts[i].Role = role
			a.save()
			acc := a.data.Accounts[i]
			return &acc
		}
	}
	return nil
}

// SetSharedPassword says whether the shared office password still lets people in.
func (a *Accounts) SetSharedPassword(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	if on {
		a.data.SharedPassword = nil
	} else {
		off := false
		a.data.SharedPassword = &off
	}
	a.save()
}
