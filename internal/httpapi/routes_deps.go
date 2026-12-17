package httpapi

import (
	"encoding/json"
	"errors"

	"github.com/kritnambutt/hive-deck/internal/accounts"
	"github.com/kritnambutt/hive-deck/internal/deps"
)

// depsRoute is Settings › Setup (internal/deps): what the office's features need on this computer,
// and installing it.
//
//	GET  /api/setup           every need and where it stands, with each install's progress
//	POST /api/setup/install   {"ids": ["whisper-server", …]} or {"ids": ["all"]}: queues them
//	POST /api/setup/cancel    {"id": "…"}: stops one
//	POST /api/setup/open      {"id": "…"}: opens where the person does it (System Settings, Terminal)
//	GET  /api/setup/market    the marketplace: topic presets, skills and MCP servers, and where each stands
//	POST /api/setup/remove    {"ids": ["skills-remotion" or a preset's id, …]}: takes skills and servers away
//
// A preset's id installs (or removes) all of it; the pane sends the ids of what's ticked instead.
// Anyone signed in can look; only whoever runs the office installs or opens.
var depsRoute = Route{Prefix: "/api/setup", Handle: func(o *Office, r *Request) {
	if o.Deps == nil {
		Send(r.W, 404, map[string]string{"error": "This office sets nothing up"})
		return
	}
	if r.R.Method == "GET" && r.Path == "/api/setup" {
		Send(r.W, 200, map[string]any{"items": o.Deps.List(), "busy": o.Deps.Busy()})
		return
	}
	if r.R.Method == "GET" && r.Path == "/api/setup/market" {
		Send(r.W, 200, map[string]any{"market": o.Deps.Market(), "busy": o.Deps.Busy()})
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
		Send(r.W, 403, map[string]string{"error": "Only whoever runs the office can install things on its computer"})
		return
	}
	raw, _ := ReadBody(r.R, 4096)
	var body struct {
		ID  string   `json:"id"`
		IDs []string `json:"ids"`
	}
	if json.Unmarshal(raw, &body) != nil {
		Send(r.W, 400, map[string]string{"error": "Bad request"})
		return
	}
	var err error
	switch r.Path {
	case "/api/setup/install":
		err = o.Deps.Install(body.IDs...)
	case "/api/setup/cancel":
		o.Deps.Cancel(body.ID)
	case "/api/setup/open":
		err = o.Deps.Open(body.ID)
	case "/api/setup/remove":
		err = o.Deps.Remove(body.IDs...)
	default:
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	if err != nil {
		code := 409
		if errors.Is(err, deps.ErrUnknown) {
			code = 404
		}
		Send(r.W, code, map[string]string{"error": err.Error()})
		return
	}
	Send(r.W, 200, map[string]any{"items": o.Deps.List(), "market": o.Deps.Market(), "busy": o.Deps.Busy()})
}}
