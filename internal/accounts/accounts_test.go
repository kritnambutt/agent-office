package accounts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInviteIsUsedOnce(t *testing.T) {
	a := New(t.TempDir())
	inv, why := a.MakeInvite("Ada", RoleAdmin, "")
	if inv == nil {
		t.Fatal(why)
	}
	acc, why := a.Join(inv.Token, "  Grace   Hopper ", "a long password")
	if acc == nil {
		t.Fatal(why)
	}
	if acc.Name != "Grace Hopper" || acc.Role != RoleAdmin || acc.CreatedBy != "Ada" {
		t.Fatalf("account %+v", acc)
	}
	if again, _ := a.Join(inv.Token, "Someone", "a long password"); again != nil {
		t.Fatal("an invite was used twice")
	}
	if a.Check("GRACE HOPPER", "a long password") == nil || a.Check("Grace Hopper", "nope") != nil {
		t.Fatal("Check doesn't match the account's password")
	}
}

func TestNamesAreUnique(t *testing.T) {
	a := New(t.TempDir())
	inv, _ := a.MakeInvite("Ada", RoleMember, "Grace")
	if _, why := a.MakeInvite("Ada", RoleMember, "grace"); !strings.Contains(why, "open invite") {
		t.Fatalf("second invite for the name: %q", why)
	}
	a.Join(inv.Token, "", "a long password")
	if _, why := a.MakeInvite("Ada", RoleMember, "GRACE"); !strings.Contains(why, "already an account") {
		t.Fatalf("invite for a taken name: %q", why)
	}
	if _, why := a.MakeInvite("Ada", RoleMember, " \u200b "); why == "" {
		t.Fatal("a blank name was accepted")
	}
}

func TestShortPasswordIsRefused(t *testing.T) {
	a := New(t.TempDir())
	inv, _ := a.MakeInvite("Ada", RoleMember, "Grace")
	if acc, why := a.Join(inv.Token, "", "short"); acc != nil || !strings.Contains(why, "at least") {
		t.Fatalf("short password: %v %q", acc, why)
	}
}

func TestAnotherProcessesChangesArePickedUp(t *testing.T) {
	dir := t.TempDir()
	a, b := New(dir), New(dir)
	if a.Any() || !a.SharedPassword() {
		t.Fatal("a new office has no accounts and the shared password on")
	}
	inv, _ := b.MakeInvite("Ada", RoleMember, "Grace")
	b.Join(inv.Token, "", "a long password")
	if !a.Any() {
		t.Fatal("an account made by another process wasn't seen")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "accounts.json"))
	os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(strings.Replace(string(raw), `"invites"`, `"sharedPassword": false, "invites"`, 1)), 0o600)
	if a.SharedPassword() {
		t.Fatal("switching the shared password off by hand wasn't seen")
	}
}
