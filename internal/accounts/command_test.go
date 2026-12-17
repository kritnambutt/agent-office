package accounts

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cli(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := Command(append([]string{"-d", dir}, args...), "/nowhere", &out, &errs)
	return code, out.String(), errs.String()
}

func TestAccountsCommand(t *testing.T) {
	dir := t.TempDir()
	if code, _, errs := cli(t, dir); code != 1 || !strings.Contains(errs, "no office has run in "+dir+" yet") {
		t.Fatalf("no office: %d %q", code, errs)
	}
	data := filepath.Join(dir, ".agent-office")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, _ := cli(t, dir, "invite", "Grace", "--admin")
	if code != 0 || !strings.HasPrefix(out, "Invite for Grace (admin), single use, valid for 7 days:\n\n  /join#") {
		t.Fatalf("invite: %d %q", code, out)
	}
	if code, _, errs := cli(t, dir, "password", "off"); code != 1 || !strings.Contains(errs, "make an admin account first") {
		t.Fatalf("password off without an admin: %d %q", code, errs)
	}
	a := New(data)
	token := strings.TrimSpace(strings.SplitN(strings.SplitN(out, "/join#", 2)[1], "\n", 2)[0])
	if acc, why := a.Join(token, "Grace", "a long password"); acc == nil {
		t.Fatal(why)
	}
	code, out, _ = cli(t, dir)
	if code != 0 || !strings.Contains(out, "Accounts (1):\n  Grace") || !strings.Contains(out, "admin   since") || !strings.Contains(out, "never signed in") {
		t.Fatalf("list: %d %q", code, out)
	}
	if code, out, _ := cli(t, dir, "role", "grace", "member"); code != 0 || out != "Grace is a member now.\n" {
		t.Fatalf("role: %d %q", code, out)
	}
	if code, _, errs := cli(t, dir, "role", "grace", "boss"); code != 2 || !strings.HasPrefix(errs, "agent-office accounts: role takes admin or member\n\n") {
		t.Fatalf("bad role: %d %q", code, errs)
	}
	_, _, _ = cli(t, dir, "role", "Grace", "admin")
	if code, out, _ := cli(t, dir, "password", "off"); code != 0 || !strings.Contains(out, "no longer signs anyone in") || New(data).SharedPassword() {
		t.Fatalf("password off: %d %q", code, out)
	}
	if code, out, _ := cli(t, dir, "revoke", "Grace"); code != 0 || out != "Revoked Grace's account. They're signed out of the office within seconds.\n" || New(data).ByName("grace") != nil {
		t.Fatalf("revoke: %d %q", code, out)
	}
	if code, _, errs := cli(t, dir, "revoke", "Grace"); code != 1 || errs != "agent-office accounts: there's no account called Grace\n" {
		t.Fatalf("revoke again: %d %q", code, errs)
	}
}

func TestCancelTakesBackAnInvite(t *testing.T) {
	a := New(t.TempDir())
	inv, _ := a.MakeInvite("Ada", RoleMember, "")
	if !a.Cancel(inv.ID) || a.Cancel(inv.ID) || a.FindInvite(inv.Token) != nil {
		t.Fatal("the invite is still open")
	}
}
