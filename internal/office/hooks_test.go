package office

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The hook server answers as the Node office's does: only a provider's route takes a POST, a body
// that isn't JSON is turned away where the provider's hooks always send JSON, and a worker the
// office doesn't have gets 401.
func TestHookServerAnswersAsNodeDoes(t *testing.T) {
	o := &Office{}
	for _, c := range []struct {
		method, path, body string
		status             int
		reply              string
	}{
		{"GET", "/hooks/claude?worker=w-1", "", 404, `{"ok":false}`},
		{"POST", "/hooks/nowhere?worker=w-1", "{}", 404, `{"ok":false}`},
		{"POST", "/office/elsewhere", "{}", 404, `{"ok":false}`},
		{"POST", "/hooks/codex?worker=w-1", "not json", 400, `{"ok":false}`},
		{"POST", "/hooks/claude?worker=w-1&event=Stop", "not json", 401, `{}`},
		{"POST", "/hooks/codex?worker=w-1&event=Stop", `{"session_id":"s"}`, 401, `{}`},
		// The floor's workers, for a worker that says who it is.
		{"GET", "/office/workers?worker=w-1", "", 401, `{"error":"Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"}`},
		{"POST", "/office/workers/home?worker=w-1", "{}", 401, `{"error":"Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"}`},
		// The task queue, for the board agents.
		{"GET", "/office/queue?worker=w-1", "", 401, `{"error":"Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"}`},
		// A /solo, /team or /swarm worker's handoff.
		{"GET", "/office/project?worker=w-1", "", 405, `{"error":"POST a report"}`},
		{"POST", "/office/project?worker=w-1", "the plan", 401, `{"error":"Run office-project inside your own worker terminal."}`},
		// A team's board (Go's office only).
		{"GET", "/office/board?worker=w-1", "", 401, `{"error":"Run office-board inside your own worker terminal."}`},
		{"DELETE", "/office/board?worker=w-1", "", 405, `{"error":"GET or POST the board"}`},
		{"POST", "/office/board/wait?worker=w-1", "", 405, `{"error":"GET or POST the board"}`},
		{"GET", "/office/board/fork?worker=w-1", "", 405, `{"error":"GET or POST the board"}`},
		{"POST", "/office/board/swarm?worker=w-1", "", 405, `{"error":"GET or POST the board"}`},
		{"GET", "/office/board/nope?worker=w-1", "", 404, `{"error":"No such board call."}`},
		{"GET", "/office/board/swarm?worker=w-1", "", 401, `{"error":"Run office-board inside your own worker terminal."}`},
		// The code tools (Go's office only).
		{"POST", "/office/code?worker=w-1", `{"tool":"outline","file":"a.go"}`, 401, `{"error":"Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"}`},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer tok")
		o.serveHook(rec, req)
		if rec.Code != c.status || rec.Body.String() != c.reply || rec.Header().Get("content-type") != "application/json" {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}
