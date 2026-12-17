package httpapi

// The phone's way in (internal/phone): GET says whether the office is on this computer's Tailscale
// network and at which https address, for the Pair a phone window's QR code; POST { on } puts it
// there with Tailscale Serve, or takes it off. Only an admin may switch it.

import (
	"encoding/json"
)

var phoneRoute = Route{Paths: []string{"/api/phone"}, Handle: func(o *Office, r *Request) {
	if o.Phone == nil {
		Send(r.W, 404, errBody{"This office has no phone settings"})
		return
	}
	switch r.R.Method {
	case "GET":
		Send(r.W, 200, o.Phone.Status(r.R.Context()))
	case "POST":
		id := ""
		if r.Session.Account != nil {
			id = r.Session.Account.ID
		}
		if !SameOrigin(r.R, o.Cfg) {
			Send(r.W, 403, errBody{"Forbidden"})
			return
		}
		if !o.MeOf(id).Admin {
			Send(r.W, 403, errBody{"Only an admin can put the office on Tailscale"})
			return
		}
		raw, err := ReadBody(r.R, 256)
		var body struct {
			On *bool `json:"on"`
		}
		if err != nil || json.Unmarshal(raw, &body) != nil || body.On == nil {
			Send(r.W, 400, errBody{`Send { "on": true } or { "on": false }`})
			return
		}
		Send(r.W, 200, o.Phone.Set(r.R.Context(), *body.On))
	default:
		Send(r.W, 405, errBody{"Method not allowed"})
	}
}}
