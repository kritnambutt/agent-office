package httpapi

// Signing in and out: the office password, an account's own, an invite link, a claim link, and a
// sign-in link printed in the office's terminal (src/server/http/routes/auth.ts).

import (
	"encoding/json"
	"log"
	"strings"
)

const tooManyAttempts = "Too many attempts. Try again in a few minutes."

type errBody struct {
	Error string `json:"error"`
}

// readGuess counts a password, claim-token or invite guess against the IP, then reads the small
// JSON body. ok is false once it has already answered (rate limited, or a bad body).
func readGuess(o *Office, r *Request) (ip string, body map[string]any, ok bool) {
	ip = ClientIP(r.R, o.Cfg.TrustProxy)
	// Counted before the body is read, so parallel guesses can't all slip under the limit.
	if !o.Auth.AllowAttempt(ip) {
		Send(r.W, 429, errBody{tooManyAttempts})
		return "", nil, false
	}
	b, err := ReadBody(r.R, 4096)
	if err == nil && json.Unmarshal(b, &body) == nil && body != nil {
		return ip, body, true
	}
	Send(r.W, 400, errBody{"Bad request"})
	return "", nil, false
}

func (o *Office) signedIn(r *Request, accountID string) [2]string {
	return [2]string{"Set-Cookie", o.Auth.Cookie(r.R, o.Auth.Issue(accountID), IsSecure(r.R, o.Cfg))}
}

var ok = map[string]bool{"ok": true}

// login: with a name, that person's own account; without one, the shared office password (while it's on).
func login(o *Office, r *Request) {
	ip, body, good := readGuess(o, r)
	if !good {
		return
	}
	name := strings.TrimSpace(Str(body["name"], 64))
	password := Str(body["password"], 512)
	if name != "" {
		acc := o.Accounts.Check(name, password)
		if acc == nil {
			Send(r.W, 401, errBody{"Wrong name or password"})
			return
		}
		o.Auth.RecordSuccess(ip)
		Send(r.W, 200, ok, o.signedIn(r, acc.ID))
		return
	}
	if !o.Accounts.SharedPassword() {
		Send(r.W, 401, errBody{"Sign in with your name and your own password"})
		return
	}
	if !o.Auth.CheckPassword(password) {
		msg := "Wrong password"
		if o.Accounts.Any() {
			msg = "Wrong password. With an account of your own, type your name too."
		}
		Send(r.W, 401, errBody{msg})
		return
	}
	o.Auth.RecordSuccess(ip)
	Send(r.W, 200, ok, o.signedIn(r, ""))
}

// LoginOptions is which fields the sign-in forms ask for.
func (o *Office) LoginOptions() map[string]bool {
	return map[string]bool{"accounts": o.Accounts.Any(), "shared": o.Accounts.SharedPassword()}
}

var loginRoute = Route{Method: "POST", Paths: []string{"/api/login"}, Public: true, Handle: login}

var loginOptionsRoute = Route{Method: "GET", Paths: []string{"/api/login"}, Public: true, Handle: func(o *Office, r *Request) {
	Send(r.W, 200, o.LoginOptions())
}}

// joinRoute is an invite link: peek says who it's for; otherwise it makes the account and signs it
// in. Counted like a password guess, since the token is one.
var joinRoute = Route{Method: "POST", Paths: []string{"/api/join"}, Public: true, Handle: func(o *Office, r *Request) {
	ip, body, good := readGuess(o, r)
	if !good {
		return
	}
	token := Str(body["token"], 128)
	inv := o.Accounts.FindInvite(token)
	if inv == nil {
		Send(r.W, 410, errBody{"This invite link has expired or was already used. Ask whoever sent it for a new one."})
		return
	}
	o.Auth.RecordSuccess(ip)
	if body["peek"] == true {
		Send(r.W, 200, struct {
			Name    string `json:"name,omitempty"`
			Role    string `json:"role"`
			By      string `json:"by"`
			Project string `json:"project"`
		}{inv.Name, inv.Role, inv.CreatedBy, o.OfficeName})
		return
	}
	acc, msg := o.Accounts.Join(token, Str(body["name"], 64), Str(body["password"], 1024))
	if acc == nil {
		Send(r.W, 400, errBody{msg})
		return
	}
	log.Printf("  %s joined the office with an invite from %s", acc.Name, acc.CreatedBy)
	if o.AccountsChanged != nil {
		o.AccountsChanged()
	}
	Send(r.W, 200, struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
	}{true, acc.Name}, o.signedIn(r, acc.ID))
}}

// claimable: the generated password can still be shown, once.
func claimable(o *Office) bool {
	return o.Cfg.ClaimToken != "" && !o.Cfg.Claimed && o.Cfg.Password != ""
}

var claimableRoute = Route{Method: "GET", Paths: []string{"/api/claim"}, Public: true, Handle: func(o *Office, r *Request) {
	Send(r.W, 200, map[string]bool{"claimable": claimable(o)})
}}

// claimRoute is the one-time reveal of the generated password. After it the plaintext is gone for good.
var claimRoute = Route{Method: "POST", Paths: []string{"/api/claim"}, Public: true, Handle: func(o *Office, r *Request) {
	ip, body, good := readGuess(o, r)
	if !good {
		return
	}
	if !claimable(o) {
		Send(r.W, 410, errBody{"This office has already been claimed. Sign in with the password you saved."})
		return
	}
	if !o.Auth.CheckToken(Str(body["token"], 256), o.Cfg.ClaimToken) {
		Send(r.W, 403, errBody{"That claim link is not valid."})
		return
	}
	password := o.Cfg.Password
	if err := o.Cfg.MarkClaimed(); err != nil {
		log.Printf("agent-office: couldn't save the claim: %v", err)
	}
	o.Auth.RecordSuccess(ip)
	log.Printf("  the office password was claimed — it will not be shown again")
	Send(r.W, 200, map[string]string{"password": password}, o.signedIn(r, ""))
}}

// linkRoute trades a sign-in link the office printed in its terminal (/login#key=…) for a session, once.
var linkRoute = Route{Method: "POST", Paths: []string{"/api/link"}, Public: true, Handle: func(o *Office, r *Request) {
	ip, body, good := readGuess(o, r)
	if !good {
		return
	}
	if !o.Accounts.SharedPassword() || !o.Auth.UseLinkKey(Str(body["key"], 128)) {
		Send(r.W, 410, errBody{"That sign-in link was already used. Sign in with the office password."})
		return
	}
	o.Auth.RecordSuccess(ip)
	Send(r.W, 200, ok, o.signedIn(r, ""))
}}

var logoutRoute = Route{Method: "POST", Paths: []string{"/api/logout"}, Public: true, Handle: func(o *Office, r *Request) {
	Send(r.W, 200, ok, [2]string{"Set-Cookie", o.Auth.ClearCookie(r.R)})
}}

var whoamiRoute = Route{Paths: []string{"/api/whoami"}, Handle: func(o *Office, r *Request) {
	id := ""
	if r.Session.Account != nil {
		id = r.Session.Account.ID
	}
	Send(r.W, 200, struct {
		OK bool `json:"ok"`
		Me Me   `json:"me"`
	}{true, o.MeOf(id)})
}}
