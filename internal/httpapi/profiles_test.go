package httpapi

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/kritnambutt/agent-office/internal/agentstats"
	"github.com/kritnambutt/agent-office/internal/events"
)

func TestProfilesReadTheEventLog(t *testing.T) {
	o, srv := office(t)
	store := events.Open(filepath.Join(t.TempDir(), "events"))
	o.Journals = func() []Journal {
		return []Journal{{Floor: "main", Name: "agent-office", Store: store, Live: map[string]string{"w-1": "Ada"}}}
	}
	store.Append(events.Event{Worker: "w-1", Kind: events.Hire, Name: "Ada", Provider: "codex", At: 1000, Text: "Fix it"})
	store.Append(events.Event{Worker: "w-1", Kind: events.ToolStart, Tool: "Bash", Call: "a", At: 2000})
	store.Append(events.Event{Worker: "w-2", Kind: events.Hire, Name: "Grace", Provider: "claude", At: 900})

	c := newClient(t, srv)
	if res, _ := c.do("GET", "/api/profiles/main", ""); res.StatusCode != 401 {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)

	var floor agentstats.Floor
	res, body := c.do("GET", "/api/profiles/main", "")
	if json.Unmarshal([]byte(body), &floor) != nil || res.StatusCode != 200 || len(floor.Workers) != 2 || !floor.Workers[0].Live || floor.Workers[0].ToolCalls != 1 {
		t.Fatalf("floor: %d %s", res.StatusCode, body)
	}
	var one struct {
		Profile agentstats.Profile
		Live    bool
	}
	res, body = c.do("GET", "/api/profiles/main/w-1", "")
	if json.Unmarshal([]byte(body), &one) != nil || res.StatusCode != 200 || !one.Live || one.Profile.Doing != "Running Bash" || len(one.Profile.Prompts) != 1 {
		t.Fatalf("profile: %d %s", res.StatusCode, body)
	}
	for _, path := range []string{"/api/profiles/nope", "/api/profiles/main/w-9", "/api/profiles/main/w-1/x", "/api/profiles/main/..%2Fx"} {
		if res, _ := c.do("GET", path, ""); res.StatusCode != 404 {
			t.Errorf("%s: %d", path, res.StatusCode)
		}
	}
}
