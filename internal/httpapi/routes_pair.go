package httpapi

// Pairing a phone with a 6-digit code (internal/auth/pair.go): a signed-in browser asks for one,
// and the phone's sign-in page trades it for a session as the same person.

import (
	"time"
)

// pairRoute makes a code for whoever is signed in: { code, until } with until in ms.
var pairRoute = Route{Method: "POST", Paths: []string{"/api/pair"}, Handle: func(o *Office, r *Request) {
	id := ""
	if r.Session.Account != nil {
		id = r.Session.Account.ID
	}
	code, until := o.Auth.PairCode(id, time.Now())
	Send(r.W, 200, struct {
		Code  string `json:"code"`
		Until int64  `json:"until"`
	}{code, until.UnixMilli()})
}}

// pairUseRoute trades a code for a session, once, counted against the address like a password.
var pairUseRoute = Route{Method: "POST", Paths: []string{"/api/pair/use"}, Public: true, Handle: func(o *Office, r *Request) {
	ip, body, good := readGuess(o, r)
	if !good {
		return
	}
	id, used := o.Auth.UsePairCode(Str(body["code"], 16), time.Now())
	if !used || (id == "" && !o.Accounts.SharedPassword()) {
		Send(r.W, 401, errBody{"That code didn't work. Codes work once, for 2 minutes: make a new one on your computer."})
		return
	}
	o.Auth.RecordSuccess(ip)
	Send(r.W, 200, ok, o.signedIn(r, id))
}}
