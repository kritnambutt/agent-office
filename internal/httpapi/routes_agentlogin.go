package httpapi

import (
	"encoding/json"

	"github.com/kritnambutt/hive-deck/internal/accounts"
	"github.com/kritnambutt/hive-deck/internal/agentlogin"
	"github.com/kritnambutt/hive-deck/internal/providers"
)

// agentLoginRoute is Settings › Sign-ins (internal/agentlogin): each agent CLI on this computer,
// whether it's signed in, and signing it in through its own browser sign-in, one provider at a time.
//
//	GET  /api/agents/login          {"agents": [readiness…], "flows": [sign-ins under way…], "oneClick": [providers…]}
//	POST /api/agents/login/start    {"provider": "codex"}: runs its CLI's sign-in, which opens the browser
//	POST /api/agents/login/code     {"provider", "code"}: the code the sign-in page showed, where the CLI asks for one
//	POST /api/agents/login/cancel   {"provider"}
//	POST /api/agents/login/signout  {"provider"}
//
// Anyone signed in can look; only whoever runs the office signs its CLIs in or out.
var agentLoginRoute = Route{Prefix: "/api/agents/login", Handle: func(o *Office, r *Request) {
	if o.Logins == nil || o.Ready == nil {
		Send(r.W, 404, map[string]string{"error": "This office signs nothing in"})
		return
	}
	state := func() map[string]any {
		var one []string
		for _, p := range providers.Order {
			if agentlogin.OneClick(p) {
				one = append(one, p)
			}
		}
		return map[string]any{"agents": o.Ready.All(), "flows": o.Logins.List(), "oneClick": one}
	}
	if r.R.Method == "GET" && r.Path == "/api/agents/login" {
		Send(r.W, 200, state())
		return
	}
	if r.R.Method != "POST" {
		Send(r.W, 405, map[string]string{"error": "Method not allowed"})
		return
	}
	if !SameOrigin(r.R, o.Cfg) {
		Send(r.W, 403, map[string]string{"error": "Forbidden"})
		return
	}
	if a := r.Session; a != nil && a.Account != nil && a.Account.Role != accounts.RoleAdmin {
		Send(r.W, 403, map[string]string{"error": "Only whoever runs the office can sign its agents in"})
		return
	}
	raw, _ := ReadBody(r.R, 4096)
	var body struct {
		Provider string `json:"provider"`
		Code     string `json:"code"`
	}
	if json.Unmarshal(raw, &body) != nil || !agentlogin.OneClick(body.Provider) {
		Send(r.W, 400, map[string]string{"error": "Bad request"})
		return
	}
	why := ""
	switch r.Path {
	case "/api/agents/login/start":
		why = o.Logins.Start(body.Provider)
	case "/api/agents/login/code":
		why = o.Logins.Code(body.Provider, body.Code)
	case "/api/agents/login/cancel":
		o.Logins.Cancel(body.Provider)
	case "/api/agents/login/signout":
		why = o.Logins.SignOut(body.Provider)
	default:
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	if why != "" {
		Send(r.W, 409, map[string]string{"error": why})
		return
	}
	Send(r.W, 200, state())
}}
