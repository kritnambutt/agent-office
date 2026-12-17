package workers

import "encoding/json"

// owner is the account that hired w, whose sign-ins it runs on: "" for the office's own. It's
// kept as workers.json has it (persist.go).
func (w *worker) owner() string {
	var s string
	if raw, ok := w.extra["owner"]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func jsonString(s string) json.RawMessage {
	raw, _ := json.Marshal(s)
	return raw
}

// OwnerOf is the account a worker runs as, if not the office.
func (m *Manager) OwnerOf(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.workers[id]; w != nil {
		return w.owner()
	}
	return ""
}
