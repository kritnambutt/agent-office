package auth

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/kritnambutt/agent-office/internal/accounts"
	"github.com/kritnambutt/agent-office/internal/config"
)

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func newAuth(t *testing.T) *Auth {
	return New(random(32), random(16), "secret", accounts.New(t.TempDir()))
}

func TestSignInLinkWorksOnce(t *testing.T) {
	a := newAuth(t)
	key := a.LinkKey()
	if !regexp.MustCompile(`^[\w-]{32}$`).MatchString(key) {
		t.Fatalf("key %q", key)
	}
	if !a.UseLinkKey(key) || a.UseLinkKey(key) {
		t.Fatal("a sign-in link must work exactly once")
	}
}

func TestMadeUpOrOtherOfficesKeyIsNotALink(t *testing.T) {
	a := newAuth(t)
	a.LinkKey()
	other := newAuth(t).LinkKey()
	for _, k := range []string{"", "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", other} {
		if a.UseLinkKey(k) {
			t.Fatalf("%q signed in", k)
		}
	}
}

func TestOnlyNewestLinksAreKept(t *testing.T) {
	a := newAuth(t)
	first := a.LinkKey()
	later := make([]string, 8)
	for i := range later {
		later[i] = a.LinkKey()
	}
	if a.UseLinkKey(first) {
		t.Fatal("the oldest link should be forgotten")
	}
	for _, k := range later {
		if !a.UseLinkKey(k) {
			t.Fatal("a newer link was lost")
		}
	}
}

func TestIssuedCookieVerifies(t *testing.T) {
	a := newAuth(t)
	if s := a.Verify(a.Issue("")); s == nil || s.Account != nil {
		t.Fatalf("shared session = %+v", s)
	}
	if a.Verify(a.Issue("")+"x") != nil || a.Verify("") != nil || a.Verify("abc.def") != nil {
		t.Fatal("a tampered cookie verified")
	}
	if a.Verify(a.Issue("nobody")) != nil {
		t.Fatal("a cookie for a missing account verified")
	}
}

func TestTooManyAttemptsAreRefused(t *testing.T) {
	a := newAuth(t)
	for i := 0; i < 10; i++ {
		if !a.AllowAttempt("1.2.3.4") {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	if a.AllowAttempt("1.2.3.4") {
		t.Fatal("the 11th attempt was allowed")
	}
	if !a.AllowAttempt("5.6.7.8") {
		t.Fatal("another address was refused")
	}
}

// vectors are made by the Node office (scripts/go-auth-vectors.ts): the Go office has to take its
// password hashes and cookies as they are, so people stay signed in across the switch.
type vectors struct {
	Password string `json:"password"`
	Config   struct {
		Secret string `json:"secret"`
		Salt   string `json:"salt"`
	} `json:"config"`
	Accounts        json.RawMessage `json:"accounts"`
	AccountPassword string          `json:"accountPassword"`
	SharedCookie    string          `json:"sharedCookie"`
	AccountCookie   string          `json:"accountCookie"`
	AccountID       string          `json:"accountId"`
}

func TestNodeOfficesSignInStillWorks(t *testing.T) {
	raw, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "accounts.json"), v.Accounts, 0o600); err != nil {
		t.Fatal(err)
	}
	acc := accounts.New(dir)
	salt, _ := hex.DecodeString(v.Config.Salt)
	verifier := config.HashPassword(v.Password, salt)
	a := New(verifier, salt, v.Config.Secret, acc)

	if !a.CheckPassword(v.Password) || a.CheckPassword(v.Password+" ") {
		t.Fatal("the Node password doesn't check")
	}
	if s := a.Verify(v.SharedCookie); s == nil || s.Account != nil {
		t.Fatalf("Node shared-password cookie = %+v", s)
	}
	if s := a.Verify(v.AccountCookie); s == nil || s.Account == nil || s.Account.ID != v.AccountID {
		t.Fatalf("Node account cookie = %+v", s)
	}
	if got := acc.Check("grace", v.AccountPassword); got == nil || got.ID != v.AccountID {
		t.Fatal("the Node account's password doesn't check")
	}
	if acc.Check("Grace", "wrong") != nil {
		t.Fatal("a wrong password checked")
	}
	// A different password signs shared sessions out, but not account sessions.
	other := New(config.HashPassword("changed", salt), salt, v.Config.Secret, acc)
	if other.Verify(v.SharedCookie) != nil || other.Verify(v.AccountCookie) == nil {
		t.Fatal("a password change should sign out shared sessions only")
	}
}
