package workers

import (
	"encoding/json"
	"time"

	"github.com/kritnambutt/agent-office/internal/events"
)

// The nudge: a Claude Code worker that reads or searches files three times running is told, once
// in a while, that the office's code tools answer by symbol for less (internal/code). The words go
// back as its PostToolUse hook's additionalContext, which Claude Code hands the model.

const (
	nudgeAfter = 3
	nudgeEvery = 2 * time.Minute
)

// NudgeText is what the worker is told.
const NudgeText = "Tip from the office: you've read or searched files several times in a row. The office-code tools " +
	"answer by symbol for fewer tokens: outline <file> for a file's structure, symbol with body: true for one " +
	"function or class, refs for where it's used, impls for where it's implemented."

type reading struct {
	run    int
	nudged time.Time
}

// codeTools is whether the floor's workers get the code tools.
func (m *Manager) codeTools() bool { return m.o.CodeTools == nil || m.o.CodeTools() }

// nudge counts tool, a Claude Code tool that just ran, and is the hook's answer when it's time to
// nudge: "" otherwise. m.mu is held.
func (m *Manager) nudge(w *worker, tool string) string {
	if tool != "Read" && tool != "Grep" {
		w.reading.run = 0
		return ""
	}
	w.reading.run++
	now := time.Now()
	if w.reading.run < nudgeAfter || now.Sub(w.reading.nudged) < nudgeEvery || !m.codeTools() {
		return ""
	}
	w.reading.run, w.reading.nudged = 0, now
	ev := events.Event{Kind: events.Guard, Tool: tool, Status: "nudge", Rule: "office-code"}
	ev.SetText(NudgeText)
	m.record(w, ev)
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PostToolUse", "additionalContext": NudgeText}})
	return string(b)
}
