package office

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/kritnambutt/hive-deck/internal/workers"
)

// The loopback-only server for the workers' own calls: their agents' hook events, each provider on
// its route /hooks/<provider>, and the floor's workers for the office-workers command and MCP server
// on /office/workers (officeworkers.go), and the task queue for the board agents on /office/queue
// (queue.go), and the handoffs of /solo, /team and /swarm workers on /office/project and their
// board on /office/board (project.go).
// Workers' terminals outlive a restart of
// the office with its address in their environment, so it listens where the last office did when
// that port is free.

// hookBodyLimit is the most a hook event may carry.
const hookBodyLimit = 1024 * 1024

var bearer = regexp.MustCompile(`(?i)^Bearer\s+`)

// startHooks starts the hook server, and says where it listens ("" when it couldn't).
func (o *Office) startHooks() string {
	portFile := filepath.Join(o.cfg.DataDir, "hook-port")
	last := 0
	if b, err := os.ReadFile(portFile); err == nil {
		last, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(last))
	if err != nil && last != 0 {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		log.Printf("agent-office: hook server: %v", err)
		return ""
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = os.WriteFile(portFile, []byte(strconv.Itoa(port)), 0o600)
	o.hooks = &http.Server{Handler: http.HandlerFunc(o.serveHook)}
	go func() {
		if err := o.hooks.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("agent-office: hook server: %v", err)
		}
	}()
	return "http://127.0.0.1:" + strconv.Itoa(port)
}

func hookReply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("content-type", "application/json")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// serveHook takes one call on the hook server.
func (o *Office) serveHook(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/office/workers" || strings.HasPrefix(r.URL.Path, "/office/workers/") {
		o.serveOfficeWorkers(w, r)
		return
	}
	if r.URL.Path == "/office/queue" {
		o.serveOfficeQueue(w, r)
		return
	}
	if r.URL.Path == "/office/board" || strings.HasPrefix(r.URL.Path, "/office/board/") {
		o.serveOfficeBoard(w, r)
		return
	}
	if r.URL.Path == "/office/project" {
		o.serveOfficeProject(w, r)
		return
	}
	if r.URL.Path == "/office/artifacts" || strings.HasPrefix(r.URL.Path, "/office/artifacts/") {
		o.serveArtifacts(w, r)
		return
	}
	if r.URL.Path == "/office/code" {
		o.serveCode(w, r)
		return
	}
	route, _ := strings.CutPrefix(r.URL.Path, "/hooks/")
	if route == r.URL.Path {
		route = ""
	}
	strict, ok := workers.HookStrictJSON(route)
	if r.Method != http.MethodPost || !ok {
		hookReply(w, http.StatusNotFound, `{"ok":false}`)
		return
	}
	var payload any = map[string]any{}
	body, err := io.ReadAll(io.LimitReader(r.Body, hookBodyLimit+1))
	if err == nil && len(body) > hookBodyLimit {
		err = errors.New("too large")
	}
	if err == nil && len(body) > 0 {
		var v any
		if err = json.Unmarshal(body, &v); err == nil {
			payload = v
		}
	}
	if err != nil && strict {
		hookReply(w, http.StatusBadRequest, `{"ok":false}`)
		return
	}
	// Otherwise a bad payload still counts as the event.
	token := bearer.ReplaceAllString(r.Header.Get("Authorization"), "")
	q := r.URL.Query()
	id := q.Get("worker")
	o.mu.Lock()
	f := o.workerFloor(id)
	o.mu.Unlock()
	if f == nil {
		hookReply(w, http.StatusUnauthorized, `{}`)
		return
	}
	// The answer is what the agent's hook prints: a decision of the guard's on a tool call, or {}.
	if taken, answer := f.workers.Hook(route, id, token, q.Get("event"), payload); taken {
		hookReply(w, http.StatusOK, answer)
	} else {
		hookReply(w, http.StatusUnauthorized, `{}`)
	}
}
