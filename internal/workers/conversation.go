package workers

// Where a worker's own CLI keeps its conversation, and the folder it works in, for the phone's chat
// and files (internal/convo, office/phone.go).

import (
	"encoding/json"
	"path/filepath"

	"github.com/kritnambutt/hive-deck/internal/convo"
)

// Conversation is the file a worker's CLI keeps its conversation in, and in what format: Codex's
// rollout, or a transcript laid out as Claude Code's. "" for a worker whose CLI keeps none the
// office knows of (its event log stands in, internal/convo).
func (m *Manager) Conversation(id string) (file string, format convo.Format) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return "", ""
	}
	var codex string
	if raw, ok := w.extra["codexTranscript"]; ok && json.Unmarshal(raw, &codex) == nil && filepath.IsAbs(codex) {
		return codex, convo.Codex
	}
	if t := m.tracker(w).Transcript; filepath.IsAbs(t) {
		return t, convo.Claude
	}
	return "", ""
}

// WorkDir is the folder a worker works in: its worktree, its workspace across repositories, or the
// project itself. "" for no such worker.
func (m *Manager) WorkDir(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return ""
	}
	return m.cwd(&w.info)
}
