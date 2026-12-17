package workers

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/providers"
	"github.com/kritnambutt/agent-office/internal/shared"
	"github.com/kritnambutt/agent-office/internal/usage"
)

// workers.json is every worker as the office last saw it, in the Node office's format
// (src/server/workers/persist.ts), so either office picks up the other's workers.

// savedPty is a worker's terminal in the host as of the last save.
type savedPty struct {
	ID           string                `json:"id"`
	Status       protocol.WorkerStatus `json:"status"`
	Acked        bool                  `json:"acked"`
	WaitingSince *float64              `json:"waitingSince,omitempty"`
}

// What a worker with a live terminal can be doing.
var running = []protocol.WorkerStatus{"starting", "idle", "working", "done", "needs_input"}

// managed are the keys this office writes itself; any other key a worker was saved with (its
// owner, usage tracker and reported usage, kept by parts not ported yet) is written back as it was.
var managed = []string{"id", "kind", "provider", "model", "effort", "deskId", "name", "color", "createdBy", "createdAt", "prompt",
	"worktree", "repos", "title", "sessionId", "activity", "task", "pr", "pastPrs", "meeting", "workedMs", "hookToken", "pty", "midTurn"}

type kv struct {
	k string
	v any
}

// persist saves every worker; m.mu is held.
func (m *Manager) persist() {
	if m.shut {
		return
	}
	now := float64(time.Now().UnixMilli())
	var buf bytes.Buffer
	buf.WriteString("[")
	for i, w := range m.list() {
		// The usage a provider reports, for one whose usage nothing else keeps.
		m.keepUsage(w)
		in := w.info
		fields := []kv{{"id", in.Id}}
		if v, ok := w.extra["owner"]; ok {
			fields = append(fields, kv{"owner", v})
		}
		fields = append(fields,
			kv{"kind", in.Kind}, kv{"provider", in.Provider}, kv{"model", in.Model}, kv{"effort", in.Effort},
			kv{"deskId", in.DeskId}, kv{"name", in.Name}, kv{"color", in.Color}, kv{"createdBy", in.CreatedBy},
			kv{"createdAt", in.CreatedAt}, kv{"prompt", in.Prompt}, kv{"worktree", in.Worktree}, kv{"repos", in.Repos},
			kv{"title", in.Title}, kv{"sessionId", in.SessionId}, kv{"activity", in.Activity}, kv{"task", in.Task},
			kv{"pr", in.Pr}, kv{"pastPrs", in.PastPrs}, kv{"meeting", in.Meeting}, kv{"workedMs", workedTotal(in, now)})
		keys := make([]string, 0, len(w.extra))
		for k := range w.extra {
			if k != "owner" {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			fields = append(fields, kv{k, w.extra[k]})
		}
		var pty *savedPty
		if w.proc != nil && w.proc.ID() != "" {
			pty = &savedPty{ID: w.proc.ID(), Status: in.Status, Acked: in.Acked, WaitingSince: in.WaitingSince}
		}
		fields = append(fields, kv{"hookToken", w.hookToken}, kv{"pty", pty},
			kv{"midTurn", !m.stopping && (w.interrupted || midTurn(w))})
		if i > 0 {
			buf.WriteString(",")
		}
		buf.WriteString("\n  {")
		first := true
		for _, f := range fields {
			raw := marshalField(f.v)
			if raw == nil {
				continue
			}
			if !first {
				buf.WriteString(",")
			}
			first = false
			key, _ := json.Marshal(f.k)
			buf.WriteString("\n    ")
			buf.Write(key)
			buf.WriteString(": ")
			buf.Write(indent(raw, "    "))
		}
		buf.WriteString("\n  }")
	}
	if len(m.order) > 0 {
		buf.WriteString("\n")
	}
	buf.WriteString("]")
	// Disk trouble shouldn't take the office down.
	_ = os.WriteFile(m.statePath, buf.Bytes(), 0o600)
}

// marshalField is a value as JSON, or nil where JSON.stringify leaves the key out (undefined).
func marshalField(v any) json.RawMessage {
	switch x := v.(type) {
	case json.RawMessage:
		return x
	case nil:
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil || string(raw) == "null" {
		return nil
	}
	return raw
}

// indent lays a value out as JSON.stringify(x, null, 2) does, nested under prefix.
func indent(raw json.RawMessage, prefix string) []byte {
	var out bytes.Buffer
	if err := json.Indent(&out, raw, prefix, "  "); err != nil {
		return raw
	}
	// Go writes [] and {} for empty ones as JS does; it escapes <, > and & where JS doesn't.
	b := out.Bytes()
	b = bytes.ReplaceAll(b, []byte(`<`), []byte("<"))
	b = bytes.ReplaceAll(b, []byte(`>`), []byte(">"))
	b = bytes.ReplaceAll(b, []byte(`&`), []byte("&"))
	return b
}

// WorkedMs is how long a worker has worked, counting the stretch it's in; nil for none.
func WorkedMs(in protocol.WorkerInfo, now float64) *float64 { return workedTotal(in, now) }

// workedTotal is how long a worker has worked, counting the stretch it's in (clock.ts workedMs).
func workedTotal(in protocol.WorkerInfo, now float64) *float64 {
	ms := deref(in.WorkedMs)
	if in.WorkingSince != nil {
		ms += max(0, now-*in.WorkingSince)
	}
	if ms <= 0 {
		return nil
	}
	return &ms
}

// restore takes back the saved workers, each at its desk while it's free, all offline; m.mu is
// held or not needed yet.
func (m *Manager) restore() {
	data, err := os.ReadFile(m.statePath)
	if err != nil {
		return
	}
	var saved []map[string]json.RawMessage
	if json.Unmarshal(data, &saved) != nil {
		return // corrupt state file: start fresh
	}
	for _, s := range saved {
		var id, deskID string
		get(s, "id", &id)
		get(s, "deskId", &deskID)
		if _, ok := seats[deskID]; id == "" || !ok || m.deskOccupied(deskID) {
			continue
		}
		info := protocol.WorkerInfo{Id: id, DeskId: deskID, Status: "offline", Acked: true, Cols: 100, Rows: 30, Viewers: []string{}, ViewerIds: []string{}}
		var kind, provider string
		get(s, "kind", &kind)
		if kind == "shell" {
			info.Kind = "shell"
		} else {
			info.Kind = "agent"
			get(s, "provider", &provider)
			if !slices.Contains(shared.AgentProviders, provider) {
				provider = m.o.DefaultProvider
				var tracker struct{ Transcript string }
				if get(s, "tracker", &tracker) && tracker.Transcript != "" {
					provider = "claude"
				}
			}
			p := protocol.AgentProvider(provider)
			info.Provider = &p
			// Only one its provider takes: they go on its command line.
			var model, effort string
			get(s, "model", &model)
			if model = providers.SavedModel(provider, model); model != "" {
				info.Model = &model
			}
			get(s, "effort", &effort)
			if effort = providers.SavedEffort(provider, effort); effort != "" {
				e := protocol.AgentEffort(effort)
				info.Effort = &e
			}
		}
		info.Name, info.Color, info.CreatedBy = "Worker", shared.WorkerColors[0], "?"
		get(s, "name", &info.Name)
		get(s, "color", &info.Color)
		get(s, "createdBy", &info.CreatedBy)
		info.CreatedAt = float64(time.Now().UnixMilli())
		get(s, "createdAt", &info.CreatedAt)
		getPtr(s, "prompt", &info.Prompt)
		getPtr(s, "worktree", &info.Worktree)
		if info.Worktree != nil {
			get(s, "repos", &info.Repos)
		}
		getPtr(s, "title", &info.Title)
		getPtr(s, "sessionId", &info.SessionId)
		getPtr(s, "activity", &info.Activity)
		var task protocol.WorkerTask
		if get(s, "task", &task) && task.Name != "" {
			info.Task = &task
		}
		var pr protocol.WorkerInfoPr
		if get(s, "pr", &pr) && pr.Url != "" {
			info.Pr = &pr
		}
		get(s, "pastPrs", &info.PastPrs)
		if seats[deskID].Room {
			getPtr(s, "meeting", &info.Meeting)
		}
		var worked float64
		if get(s, "workedMs", &worked) && worked > 0 {
			info.WorkedMs = &worked
		}
		var token string
		get(s, "hookToken", &token)
		w := m.newWorker(info, token)
		w.dirty = false
		w.extra = map[string]json.RawMessage{}
		for k, v := range s {
			if !slices.Contains(managed, k) {
				w.extra[k] = v
			}
		}
		// Usage read off its transcript comes back with its tracker, and usage nothing else keeps
		// with it (providers.Adapter.PersistUsage).
		if a := adapter(&w.info); a != nil && a.TranscriptUsage {
			if t := m.tracker(w); t.Transcript != "" {
				u := t.Usage()
				w.info.Usage = &u
			}
		}
		if raw, ok := w.extra["agyUsage"]; ok && deref(w.info.Provider) == "antigravity" {
			t := usage.RestoreAgy(raw)
			w.agy = t
			if u := t.Usage(); !usage.IsZero(u) {
				w.info.Usage = &u
			}
		}
		if a := adapter(&w.info); a != nil && a.PersistUsage {
			if raw, ok := w.extra["usage"]; ok {
				if u := reportedUsage(raw); u != nil {
					w.info.Usage = u
				} else {
					delete(w.extra, "usage")
				}
			}
		}
		var p struct {
			ID           *string  `json:"id"`
			Status       string   `json:"status"`
			Acked        *bool    `json:"acked"`
			WaitingSince *float64 `json:"waitingSince"`
		}
		if get(s, "pty", &p) && p.ID != nil {
			st := protocol.WorkerStatus(p.Status)
			if !slices.Contains(running, st) {
				st = "idle"
			}
			w.saved = &savedPty{ID: *p.ID, Status: st, Acked: p.Acked == nil || *p.Acked, WaitingSince: p.WaitingSince}
		}
		// Mid-turn as the office went down: cut off, unless its terminal is picked back up still
		// running (adopt). An office from before midTurn only said so for a terminal in the host.
		var mid bool
		if get(s, "midTurn", &mid) {
			w.interrupted = mid
		} else {
			w.interrupted = p.Status == "working" || p.Status == "needs_input"
		}
		if info.Prompt != nil {
			w.prompts = []string{strings.TrimSpace(spaces.ReplaceAllString(*info.Prompt, " "))}
		}
		m.workers[id] = w
		m.order = append(m.order, id)
	}
}

// get reads s[key] into v, and says whether it was there and of the right type.
func get(s map[string]json.RawMessage, key string, v any) bool {
	raw, ok := s[key]
	return ok && string(raw) != "null" && json.Unmarshal(raw, v) == nil
}

func getPtr[T any](s map[string]json.RawMessage, key string, p **T) {
	var v T
	if get(s, key, &v) {
		*p = &v
	}
}
