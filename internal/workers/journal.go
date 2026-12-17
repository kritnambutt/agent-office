package workers

// What each worker does goes in the floor's event log (internal/events): what the office did with
// it (hired, prompted, resumed, sent home, its exits), every hook its CLI posts in the log's own
// words, and what it spends as it's read.

import (
	"encoding/json"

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

// feedFromLog fills w's feed from the end of its log, as the office takes it back after a restart:
// the feed lives in memory, and the log is what's left of it. Its tool calls (✗ on one that
// failed) and its subagents starting and finishing, said as the live feed says them.
func (m *Manager) feedFromLog(w *worker) {
	if m.journal == nil {
		return
	}
	for _, e := range m.journal.Tail(w.info.Id, 200) {
		at := float64(e.At)
		switch e.Kind {
		case events.ToolStart:
			noteInside(&w.info, "tool", toolLine(e), at, e.Agent, nil)
		case events.ToolEnd:
			if e.OK != nil && !*e.OK {
				noteInside(&w.info, "tool", toolLine(e)+" ✗", at, e.Agent, ptr(false))
			}
		case events.SubagentStart:
			noteInside(&w.info, "agent", "▶ "+orElse(e.AgentType, "agent"), at, e.Agent, nil)
		case events.SubagentStop:
			noteInside(&w.info, "agent", "■ "+orElse(e.AgentType, "agent")+" done", at, e.Agent, nil)
		}
	}
}

// toolLine is a logged tool call as the feed says it (describeTool, from the log's own fields).
func toolLine(e events.Event) string {
	var input any
	_ = json.Unmarshal(e.Args, &input)
	return describeTool(map[string]any{"tool_name": orElse(e.Tool, "tool"), "tool_input": input})
}

func orElse(s, or string) string {
	if s == "" {
		return or
	}
	return s
}
