package workers

import (
	"crypto/subtle"
	"encoding/json"
	"os"
	"time"

	"github.com/kritnambutt/agent-office/internal/events"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/usage"
)

// HandleHook takes an event on the hook route /hooks/route (hooks_providers.go): only from a
// running agent whose provider reports there, with its hook token. It says whether it was taken
// (src/server/workers/manager.ts handleProviderHook).
func (m *Manager) HandleHook(route, workerID, token, event string, payload any) bool {
	r, ok := hookRoutes[route]
	if !ok {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[workerID]
	if w == nil || w.proc == nil || w.info.Kind != "agent" {
		return false
	}
	own := adapter(&w.info)
	if own == nil {
		return false
	}
	reports := own.ID
	if own.HooksAs != "" {
		reports = own.HooksAs
	}
	if reports != route || subtle.ConstantTimeCompare([]byte(token), []byte(w.hookToken)) != 1 {
		return false
	}
	var before *protocol.Usage
	if w.info.Usage != nil {
		u := *w.info.Usage
		before = &u
	}
	taken := r.handle(m.handleOf(w), event, payload)
	if route == "antigravity" {
		m.followAgy(w, payload)
	}
	for _, e := range events.Convert(route, event, payload) {
		if e.Kind == events.Usage {
			// What it reports is its session's total: the log keeps what's new.
			m.recordSpend(w, before, w.info.Usage)
			continue
		}
		m.record(w, e)
	}
	return taken
}

// hookState is its provider's own state on w, made the first time it's asked for.
func (m *Manager) hookState(w *worker) any {
	if w.hookState == nil {
		w.hookState = newHookState(string(deref(w.info.Provider)))
		// What the last office knew of its rollout.
		if s, ok := w.hookState.(*codexState); ok {
			_ = json.Unmarshal(w.extra["codexTranscript"], &s.transcript)
			s.home = usage.CodexHome(m.o.Dir, os.Getenv)
		}
	}
	return w.hookState
}

// freshRun: a new run of w starts, so nothing its hooks were following of the last one is pending.
func (m *Manager) freshRun(w *worker) {
	switch s := m.hookState(w).(type) {
	case *codexState:
		s.clear()
	case *statusState:
		s.error = false
	}
}

// workerHandle is w as its provider's hooks see it (handle); m.mu is held while they run.
type workerHandle struct {
	m *Manager
	w *worker
}

func (m *Manager) handleOf(w *worker) handle { return workerHandle{m, w} }

func (h workerHandle) Info() *protocol.WorkerInfo { return &h.w.info }
func (h workerHandle) Running() bool              { return h.w.proc != nil }
func (h workerHandle) BootBlocked() *bool         { return &h.w.bootBlocked }
func (h workerHandle) LeftNeedsInputAt() *float64 { return &h.w.leftNeedsInputAt }
func (h workerHandle) FailStreak() *int           { return &h.w.failStreak }
func (h workerHandle) PendingPrompt() *string     { return &h.w.pendingPrompt }
func (h workerHandle) State() any                 { return h.m.hookState(h.w) }
func (h workerHandle) Inside() *inside            { return &h.w.inside }
func (h workerHandle) Now() float64               { return float64(time.Now().UnixMilli()) }

func (h workerHandle) Keep(key string, value any) {
	if value == nil {
		delete(h.w.extra, key)
		return
	}
	if raw, err := json.Marshal(value); err == nil {
		if h.w.extra == nil {
			h.w.extra = map[string]json.RawMessage{}
		}
		h.w.extra[key] = raw
	}
}

// Transcript is the session transcript its usage tracker (workers.json "tracker") reads.
func (h workerHandle) Transcript() string { return h.m.tracker(h.w).Transcript }

// SetTranscript points its usage tracker at path, keeping what it has read so far.
func (h workerHandle) SetTranscript(path string) {
	h.m.tracker(h.w).Transcript = path
	h.m.keepTracker(h.w)
}

func (h workerHandle) SetStatus(s protocol.WorkerStatus) { h.m.setStatus(h.w, s) }
func (h workerHandle) Emit()                             { h.m.update(h.w) }
func (h workerHandle) Persist()                          { h.m.persist() }
func (h workerHandle) NotePrompt(prompt string)          { h.m.notePrompt(h.w, prompt) }
func (h workerHandle) NoteTool(tool string)              { h.m.noteTool(h.w, tool) }
func (h workerHandle) ClearTask()                        { h.m.clearTask(h.w) }
func (h workerHandle) Prompt(text string) string         { return h.m.prompt(h.w, text, "") }

// NotePr: a pull request it opens itself (`gh pr create`) is its own, once the office's pull
// requests are ported (src/server/workers/pr.ts); until then the Node office keeps them.
func (h workerHandle) NotePr(any, string) {}

// ScheduleScan reads its usage a moment from now (usage.go).
func (h workerHandle) ScheduleScan() { h.m.scheduleScan(h.w) }

// Authenticate is the worker a call to the office's routes comes from: a running one, with its
// own hook token (src/server/workers/manager.ts authenticate).
func (m *Manager) Authenticate(id, token string) (protocol.WorkerInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil || !isRunning(w) || token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(w.hookToken)) != 1 {
		return protocol.WorkerInfo{}, false
	}
	return copyInfo(w.info), true
}

// FreeSeat is the next free desk or bean bag on the floor as it's built out (nextFreeSeat).
func (m *Manager) FreeSeat() (Seat, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return NextFreeSeat(m.deskOccupied, m.o.Wing())
}

// DefaultProvider is the provider a worker hired without one runs.
func (m *Manager) DefaultProvider() string { return m.o.DefaultProvider }
