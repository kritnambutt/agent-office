package office

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"github.com/kritnambutt/agent-office/internal/code"
	"github.com/kritnambutt/agent-office/internal/custom"
	"github.com/kritnambutt/agent-office/internal/savings"
)

// serveCode answers POST /office/code on the hook server: one of the office's code tools
// (internal/code), run for a worker on its own working folder, with the language servers the
// office keeps for every floor. The worker's MCP server (`agent-office office-code mcp`) and its
// `office-code` command call it. What an answer spared the worker reading goes in the floor's savings
// log (internal/savings).
func (o *Office) serveCode(w http.ResponseWriter, r *http.Request) {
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
	if r.Method != http.MethodPost {
		reply(http.StatusMethodNotAllowed, map[string]string{"error": "POST a tool call to /office/code"})
		return
	}
	if !custom.CodeToolsOn(custom.Dir(o.cfg.DataDir), custom.Dir(f.def.dataDir())) {
		reply(http.StatusForbidden, map[string]string{"error": "The office's code tools are turned off for this floor (⚙️ Settings › MCP servers)"})
		return
	}
	var req code.Request
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		reply(http.StatusBadRequest, map[string]string{"error": "Send the tool call as JSON: " + err.Error()})
		return
	}
	root := f.dir
	if me.Worktree != nil && me.Worktree.Path != "" {
		root = filepath.Join(f.dir, me.Worktree.Path)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	text, err := code.Tools{Pool: o.code, Root: root, Cache: &code.Cache{Dir: filepath.Join(f.def.dataDir(), "code-cache")}}.Run(ctx, req)
	switch {
	case errors.Is(err, code.ErrUsage):
		reply(http.StatusBadRequest, map[string]string{"error": err.Error()})
	case err != nil:
		reply(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		if raw := code.Spared(root, req, text); raw > 0 {
			_ = savings.Append(filepath.Join(f.def.dataDir(), savings.File), savings.Entry{Worker: id, By: savings.Code, What: req.Tool, Raw: raw, Kept: len(text)})
		}
		reply(http.StatusOK, map[string]string{"text": text})
	}
}
