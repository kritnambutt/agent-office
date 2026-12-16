package workers

// What each worker does goes in the floor's event log (internal/events): what the office did with
// it (hired, prompted, resumed, sent home, its exits), every hook its CLI posts in the log's own
// words, and what it spends as it's read.

import (
	"github.com/kritnambutt/agent-office/internal/events"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/usage"
)

// record puts e in w's log; m.mu is held.
func (m *Manager) record(w *worker, e events.Event) {
	if m.journal == nil {
		return
	}
	e.Worker = w.info.Id
	if p := deref(w.info.Provider); p != "" {
		e.Provider = string(p)
	}
	m.journal.Append(e)
}

// recordSpend logs what w spent between before and after, its usage then and now; m.mu is held.
func (m *Manager) recordSpend(w *worker, before, after *protocol.Usage) {
	if after == nil {
		return
	}
	was := protocol.Usage{}
	if before != nil {
		was = *before
	}
	delta := usage.Add(*after, was, -1)
	if usage.IsZero(delta) {
		return
	}
	delta.Model = after.Model
	m.record(w, events.Event{Kind: events.Usage, Session: deref(w.info.SessionId), Usage: &delta})
}

// Journal is the floor's event log, for reading back (nil when there's none).
func (m *Manager) Journal() *events.Store { return m.journal }
