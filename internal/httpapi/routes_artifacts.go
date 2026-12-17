package httpapi

// The artifacts agents make (internal/artifacts): their list and sharing for the harness
// (/api/artifacts), each one's page for people signed in (/a/<id>), and public links (/p/<token>),
// which anyone may open.

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/kritnambutt/hive-deck/internal/accounts"
	"github.com/kritnambutt/hive-deck/internal/artifacts"
)

// ArtifactView is an artifact as the harness lists it.
type ArtifactView struct {
	artifacts.Artifact
	// Stale says the clear button would take it.
	Stale bool `json:"stale,omitempty"`
}

// publicArtifactRoute is a public link: anyone who has it.
var publicArtifactRoute = Route{Prefix: "/p/", Public: true, Handle: func(o *Office, r *Request) {
	if o.Artifacts == nil {
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	artifacts.ServePublic(o.Artifacts).ServeHTTP(r.W, r.R)
}}

// artifactPageRoute is /a/<id>: an artifact's page, sandboxed, for people signed in to the office;
// ?download=1 hands it over as a file.
var artifactPageRoute = Route{Method: "GET", Prefix: "/a/", Handle: func(o *Office, r *Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.Path, "/a/"), "/")
	var a artifacts.Artifact
	ok := o.Artifacts != nil
	if ok {
		a, ok = o.Artifacts.Get(id)
	}
	var body []byte
	var err error
	if ok {
		body, err = o.Artifacts.Content(id)
	}
	if !ok || err != nil {
		Send(r.W, 404, map[string]string{"error": "No such artifact"})
		return
	}
	download := r.URL.Query().Get("download") == "1"
	if !download {
		o.Artifacts.Opened(id)
	}
	artifacts.Serve(r.W, a, body, true, download)
}}

// artifactsRoute is /api/artifacts and what's under it:
//
//	GET    /api/artifacts             every artifact, the latest first, and the Funnel
//	POST   /api/artifacts/<id>        {"public": bool} shares it in public or makes it private
//	DELETE /api/artifacts/<id>        deletes it
//	POST   /api/artifacts/clear       deletes the stale ones (private, unopened for 90 days)
//	POST   /api/artifacts/funnel      {"on": bool} turns Tailscale Funnel on or off (admins)
var artifactsRoute = Route{Prefix: "/api/artifacts", Handle: func(o *Office, r *Request) {
	s := o.Artifacts
	if s == nil {
		Send(r.W, 404, map[string]string{"error": "This office keeps no artifacts"})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.Path, "/api/artifacts"), "/")
	if r.R.Method == "GET" && rest == "" {
		Send(r.W, 200, o.artifactList())
		return
	}
	if r.R.Method != "POST" && r.R.Method != "DELETE" {
		Send(r.W, 405, map[string]string{"error": "Method not allowed"})
		return
	}
	if !SameOrigin(r.R, o.Cfg) {
		Send(r.W, 403, map[string]string{"error": "Forbidden"})
		return
	}
	raw, _ := ReadBody(r.R, 4096)
	switch {
	case rest == "clear" && r.R.Method == "POST":
		gone := s.Clear()
		Send(r.W, 200, map[string]any{"removed": len(gone)})
	case rest == "funnel" && r.R.Method == "POST":
		if r.Session.Account != nil && r.Session.Account.Role != accounts.RoleAdmin {
			Send(r.W, 403, map[string]string{"error": "Only the office's admins can open public links to the internet"})
			return
		}
		var body struct {
			On bool `json:"on"`
		}
		if o.ArtifactsFunnel == nil || json.Unmarshal(raw, &body) != nil {
			Send(r.W, 400, map[string]string{"error": "Tailscale isn't on this computer"})
			return
		}
		Send(r.W, 200, o.ArtifactsFunnel.Set(body.On))
	case r.R.Method == "DELETE":
		if err := s.Delete(rest); err != nil {
			Send(r.W, 404, map[string]string{"error": err.Error()})
			return
		}
		Send(r.W, 200, map[string]bool{"ok": true})
	default:
		var body struct {
			Public *bool `json:"public"`
		}
		if json.Unmarshal(raw, &body) != nil || body.Public == nil {
			Send(r.W, 400, map[string]string{"error": `Send {"public": true} or {"public": false}`})
			return
		}
		a, err := s.Share(rest, *body.Public)
		if errors.Is(err, artifacts.ErrNotFound) {
			Send(r.W, 404, map[string]string{"error": err.Error()})
			return
		}
		if err != nil {
			Send(r.W, 500, map[string]string{"error": err.Error()})
			return
		}
		Send(r.W, 200, ArtifactView{Artifact: a})
	}
}}

func (o *Office) artifactList() map[string]any {
	items := []ArtifactView{}
	for _, a := range o.Artifacts.List() {
		items = append(items, ArtifactView{Artifact: a, Stale: o.Artifacts.IsStale(a)})
	}
	out := map[string]any{"items": items}
	if o.ArtifactsFunnel != nil {
		out["funnel"] = o.ArtifactsFunnel.State()
	}
	return out
}
