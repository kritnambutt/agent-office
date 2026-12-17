package httpapi

import "encoding/json"

// pushRoute is /api/push, web push for /lite: GET is the office's key to subscribe with, POST
// keeps a browser's subscription (PushSubscription.toJSON()) and DELETE forgets it.
var pushRoute = Route{Paths: []string{"/api/push"}, Handle: func(o *Office, r *Request) {
	p := o.Push
	if p == nil {
		Send(r.W, 404, map[string]string{"error": "This office doesn't send notifications"})
		return
	}
	switch r.R.Method {
	case "GET":
		Send(r.W, 200, map[string]any{"key": p.Key()})
		return
	case "POST", "DELETE":
	default:
		Send(r.W, 405, map[string]string{"error": "Method not allowed"})
		return
	}
	if !SameOrigin(r.R, o.Cfg) {
		Send(r.W, 403, map[string]string{"error": "Forbidden"})
		return
	}
	raw, err := ReadBody(r.R, 4096)
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err != nil || json.Unmarshal(raw, &body) != nil || body.Endpoint == "" {
		Send(r.W, 400, map[string]string{"error": "Send the browser's push subscription"})
		return
	}
	if r.R.Method == "DELETE" {
		p.Unsubscribe(body.Endpoint)
		Send(r.W, 200, map[string]bool{"ok": true})
		return
	}
	who := "Someone"
	if r.Session != nil && r.Session.Account != nil {
		who = r.Session.Account.Name
	}
	if why := p.Subscribe(body.Endpoint, body.Keys.P256dh, body.Keys.Auth, who); why != "" {
		Send(r.W, 400, map[string]string{"error": why})
		return
	}
	Send(r.W, 200, map[string]bool{"ok": true})
}}
