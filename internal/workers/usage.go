package workers

// What a worker's session uses: read off its transcript (Claude Code, a custom --agent) or its
// rollout (Codex) a moment after its hooks fire, and booked in the office's ledger
// (src/server/workers/manager.ts scheduleScan and scanUsage).

import (
	"encoding/json"
	"reflect"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/usage"
)

// scanDelay: hooks fire in bursts (every tool call), so one read a moment later covers the burst.
const scanDelay = 300 * time.Millisecond

// Ledger is where the office books what its workers spend (usage.Ledger).
type Ledger interface {
	Add(protocol.Usage)
	// HiringPaused is why no agent can be hired now (the day's budget is spent), "" when one can.
	HiringPaused() string
}

// tracker is w's usage tracker, as the last office saved it (workers.json "tracker"); m.mu is held.
func (m *Manager) tracker(w *worker) *usage.Tracker {
	if w.tracker == nil {
		var saved any
		_ = json.Unmarshal(w.extra["tracker"], &saved)
		w.tracker = usage.Restore(saved)
	}
	return w.tracker
}

// keepTracker saves w's tracker with it.
func (m *Manager) keepTracker(w *worker) {
	if raw, err := json.Marshal(w.tracker); err == nil {
		if w.extra == nil {
			w.extra = map[string]json.RawMessage{}
		}
		w.extra["tracker"] = raw
	}
}

// scheduleScan reads w's usage a moment from now; m.mu is held.
func (m *Manager) scheduleScan(w *worker) {
	if w.scanTimer != nil {
		return
	}
	w.scanTimer = time.AfterFunc(scanDelay, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		w.scanTimer = nil
		if m.workers[w.info.Id] == w {
			m.scanUsage(w)
		}
	})
}

// stopScan forgets a read still to come.
func (w *worker) stopScan() {
	if w.scanTimer != nil {
		w.scanTimer.Stop()
		w.scanTimer = nil
	}
}

// scanUsage picks up what w's session logged since last time and books the difference; m.mu is held.
func (m *Manager) scanUsage(w *worker) {
	a := adapter(&w.info)
	if a == nil {
		return
	}
	if s, ok := m.hookState(w).(*codexState); ok {
		session := deref(w.info.SessionId)
		if s.transcript == "" || s.home == "" || session == "" {
			return
		}
		if u := s.reader.Read(s.transcript, session, s.home); u != nil && !reflect.DeepEqual(u, w.info.Usage) {
			m.recordSpend(w, w.info.Usage, u)
			w.info.Usage = u
			m.update(w)
			m.persist()
		}
		return
	}
	if t := w.agy; t != nil && deref(w.info.Provider) == "antigravity" {
		before := w.info.Usage
		changed := t.Scan()
		m.keepAgy(w)
		if !changed {
			return
		}
		after := t.Usage()
		w.info.Usage = &after
		m.recordSpend(w, before, &after)
		if m.o.Ledger != nil {
			was := protocol.Usage{}
			if before != nil {
				was = *before
			}
			m.o.Ledger.Add(usage.Add(after, was, -1))
		}
		m.update(w)
		m.persist()
		return
	}
	if !a.TranscriptUsage {
		return
	}
	t := m.tracker(w)
	if t.Transcript == "" {
		return
	}
	changed := t.Scan(func(h usage.Hook) {
		at := float64(time.Now().UnixMilli())
		if h.At != nil {
			at = *h.At
		}
		ok := h.Ok
		noteInside(&w.info, "hook", h.Text, at, "", &ok)
	})
	m.keepTracker(w)
	if !changed {
		return
	}
	before := protocol.Usage{}
	if w.info.Usage != nil {
		before = *w.info.Usage
	}
	after := t.Usage()
	w.info.Usage = &after
	m.recordSpend(w, &before, &after)
	if m.o.Ledger != nil {
		m.o.Ledger.Add(usage.Add(after, before, -1))
	}
	m.update(w)
	m.persist()
}

// followAgy: an agy hook names the transcript of the conversation it came from (the worker's own,
// or a subagent's); it's read a moment later for what the worker spent. m.mu is held.
func (m *Manager) followAgy(w *worker, payload any) {
	p, _ := payload.(map[string]any)
	file, _ := p["transcriptPath"].(string)
	if real := usage.AgyTranscript(file, m.home); real != "" {
		if w.agy == nil {
			w.agy = usage.RestoreAgy(w.extra["agyUsage"])
		}
		if _, known := w.agy.Files[real]; !known {
			w.agy.Follow(real)
			m.keepAgy(w)
		}
	}
	if w.agy != nil && len(w.agy.Files) > 0 {
		m.scheduleScan(w)
	}
}

// keepAgy saves w's agy tracker with it.
func (m *Manager) keepAgy(w *worker) {
	if raw, err := json.Marshal(w.agy); err == nil {
		if w.extra == nil {
			w.extra = map[string]json.RawMessage{}
		}
		w.extra["agyUsage"] = raw
	}
}
