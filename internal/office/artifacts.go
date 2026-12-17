package office

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kritnambutt/hive-deck/internal/artifacts"
)

// openArtifacts starts the public-only listener Tailscale Funnel points at, for the artifacts' public
// links (internal/artifacts). Not under `go test`, which mustn't touch the machine's Tailscale.
func (o *Office) openArtifacts() {
	if o.http.Artifacts == nil || testing.Testing() {
		return
	}
	o.artifactsPublic = artifacts.StartPublic(o.http.Artifacts, o.cfg.DataDir)
	o.http.ArtifactsFunnel = o.artifactsPublic.Funnel
}

// officeURL is where people open the office: its public address when it has one, else this computer's.
func (o *Office) officeURL() string {
	scheme := "http"
	if o.cfg.TLS != nil {
		scheme = "https"
	}
	if o.cfg.PublicHost != "" {
		return "https://" + strings.TrimSuffix(o.cfg.PublicHost, "/")
	}
	return fmt.Sprintf("%s://localhost:%d", scheme, o.cfg.Port)
}

// serveArtifacts answers `office-artifact` on the hook server (/office/artifacts): POST publishes one
// (a new one, or a new version of one by its id), GET lists them all, GET /office/artifacts/<id> is
// one's file.
func (o *Office) serveArtifacts(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, v any) {
		b, _ := json.Marshal(v)
		hookReply(w, status, string(b))
	}
	id := r.URL.Query().Get("worker")
	token := bearer.ReplaceAllString(r.Header.Get("Authorization"), "")
	o.mu.Lock()
	f := o.workerFloor(id)
	o.mu.Unlock()
	if f == nil {
		reply(http.StatusUnauthorized, map[string]string{"error": "Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"})
		return
	}
	me, ok := f.workers.Authenticate(id, token)
	if !ok {
		reply(http.StatusUnauthorized, map[string]string{"error": "Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"})
		return
	}
	s := o.http.Artifacts
	if s == nil {
		reply(http.StatusNotFound, map[string]string{"error": "This office keeps no artifacts"})
		return
	}
	one := strings.Trim(strings.TrimPrefix(r.URL.Path, "/office/artifacts"), "/")
	switch {
	case r.Method == http.MethodGet && one == "":
		reply(http.StatusOK, map[string]any{"items": s.List()})
	case r.Method == http.MethodGet:
		body, err := s.Content(one)
		if err != nil {
			reply(http.StatusNotFound, map[string]string{"error": "No artifact " + one + " (office-artifact list shows them)"})
			return
		}
		w.Header().Set("content-type", "text/plain; charset=utf-8")
		_, _ = w.Write(body)
	case r.Method == http.MethodPost && one == "":
		var req struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Kind    string `json:"kind"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, artifacts.MaxSize*2)).Decode(&req); err != nil {
			reply(http.StatusBadRequest, map[string]string{"error": "Send the artifact as JSON: " + err.Error()})
			return
		}
		a, err := s.Publish(artifacts.Publish{ID: req.ID, Title: req.Title, Kind: req.Kind, Body: []byte(req.Content),
			Floor: f.id, FloorName: f.def.Name, Worker: me.Id, By: me.Name})
		if errors.Is(err, artifacts.ErrNotFound) {
			reply(http.StatusNotFound, map[string]string{"error": "No artifact " + req.ID + " to replace (office-artifact list shows them; leave --id out for a new one)"})
			return
		}
		if err != nil {
			reply(http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		o.mu.Lock()
		verb := "made"
		if a.Version > 1 {
			verb = "updated"
		}
		o.toastAll(fmt.Sprintf("%s %s an artifact: %s", me.Name, verb, a.Title), "info")
		o.mu.Unlock()
		reply(http.StatusOK, map[string]any{"artifact": a, "url": o.officeURL() + "/a/" + a.ID})
	default:
		reply(http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST /office/artifacts"})
	}
}
