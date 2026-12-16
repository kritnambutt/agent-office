package workers

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// fakeHandle is the worker handle scripts/go-hooks-vectors.ts plays the Node office's hooks
// against: it logs every call, and moves statuses the way the manager does.
type fakeHandle struct {
	info          protocol.WorkerInfo
	running       bool
	bootBlocked   bool
	left          float64
	failStreak    int
	transcript    string
	pendingPrompt string
	state         any
	in            inside
	now           float64
	log           []any
}

func (h *fakeHandle) Info() *protocol.WorkerInfo { return &h.info }
func (h *fakeHandle) Running() bool              { return h.running }
func (h *fakeHandle) BootBlocked() *bool         { return &h.bootBlocked }
func (h *fakeHandle) LeftNeedsInputAt() *float64 { return &h.left }
func (h *fakeHandle) FailStreak() *int           { return &h.failStreak }
func (h *fakeHandle) Transcript() string         { return h.transcript }
func (h *fakeHandle) SetTranscript(p string)     { h.transcript = p }
func (h *fakeHandle) PendingPrompt() *string     { return &h.pendingPrompt }
func (h *fakeHandle) State() any                 { return h.state }
func (h *fakeHandle) Keep(string, any)           {}
func (h *fakeHandle) Inside() *inside            { return &h.in }
func (h *fakeHandle) Now() float64               { return h.now }
func (h *fakeHandle) Emit()                      { h.log = append(h.log, []any{"emit"}) }
func (h *fakeHandle) Persist()                   { h.log = append(h.log, []any{"persist"}) }
func (h *fakeHandle) NotePrompt(p string)        { h.log = append(h.log, []any{"notePrompt", p}) }
func (h *fakeHandle) NoteTool(t string)          { h.log = append(h.log, []any{"noteTool", t}) }
func (h *fakeHandle) ClearTask()                 { h.log = append(h.log, []any{"clearTask"}) }
func (h *fakeHandle) ScheduleScan()              { h.log = append(h.log, []any{"scheduleScan"}) }
func (h *fakeHandle) NotePr(c any, out string)   { h.log = append(h.log, []any{"notePr", c, out}) }
func (h *fakeHandle) Prompt(t string) string     { h.log = append(h.log, []any{"prompt", t}); return "" }

func (h *fakeHandle) SetStatus(s protocol.WorkerStatus) {
	h.log = append(h.log, []any{"setStatus", s})
	if h.info.Status == s {
		return
	}
	if h.info.Status == "needs_input" {
		h.left = h.now
	}
	h.info.Status = s
	if s != "working" && s != "needs_input" {
		h.info.Action = nil
	}
}

// snapshot is its provider's own state as the vectors write it.
func snapshot(state any) any {
	switch s := state.(type) {
	case *codexState:
		tools := [][]string{}
		for _, id := range s.toolIDs {
			tools = append(tools, []string{id, s.toolNames[id]})
		}
		pending := []string{}
		for id := range s.pending {
			pending = append(pending, id)
		}
		slices.Sort(pending)
		return map[string]any{"transcript": s.transcript, "tools": tools, "pending": pending, "permissionUnknown": s.permissionUnknown}
	case *statusState:
		return map[string]any{"error": s.error}
	}
	return nil
}

// asJSON is v as encoding/json reads it back, for comparing with what Node wrote.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHooksGoAsTheyDoInTheNodeOffice(t *testing.T) {
	data, err := os.ReadFile("testdata/hooks.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]struct {
		Provider      string              `json:"provider"`
		Running       bool                `json:"running"`
		PendingPrompt string              `json:"pendingPrompt"`
		Info          protocol.WorkerInfo `json:"info"`
		T0            float64             `json:"t0"`
		Events        []struct {
			Event   string  `json:"event"`
			Payload any     `json:"payload"`
			After   float64 `json:"after"`
		} `json:"events"`
		Steps []struct {
			Ok     bool `json:"ok"`
			Log    any  `json:"log"`
			Info   any  `json:"info"`
			Handle any  `json:"handle"`
			State  any  `json:"state"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			route, ok := hookRoutes[c.Provider]
			if !ok {
				t.Fatalf("no hook route for %s", c.Provider)
			}
			h := &fakeHandle{info: c.Info, running: c.Running, pendingPrompt: c.PendingPrompt, state: newHookState(c.Provider), now: c.T0}
			for i, ev := range c.Events {
				h.now += ev.After
				h.log = nil
				got := route.handle(h, ev.Event, ev.Payload)
				want := c.Steps[i]
				where := func(what string) string { return name + " event " + itoa(i) + " (" + ev.Event + "): " + what }
				if got != want.Ok {
					t.Fatalf("%s: took it %v, Node %v", where("ok"), got, want.Ok)
				}
				log := asJSON(t, h.log)
				if log == nil {
					log = []any{}
				}
				if !reflect.DeepEqual(log, want.Log) {
					t.Fatalf("%s\n go:   %v\n node: %v", where("calls"), log, want.Log)
				}
				if info := asJSON(t, h.info); !reflect.DeepEqual(info, want.Info) {
					g, _ := json.Marshal(info)
					n, _ := json.Marshal(want.Info)
					t.Fatalf("%s\n go:   %s\n node: %s", where("info"), g, n)
				}
				hs := asJSON(t, map[string]any{"bootBlocked": h.bootBlocked, "leftNeedsInputAt": h.left, "failStreak": h.failStreak, "transcript": h.transcript, "pendingPrompt": h.pendingPrompt})
				if !reflect.DeepEqual(hs, want.Handle) {
					t.Fatalf("%s\n go:   %v\n node: %v", where("handle"), hs, want.Handle)
				}
				if st := asJSON(t, snapshot(h.state)); !reflect.DeepEqual(st, want.State) {
					t.Fatalf("%s\n go:   %v\n node: %v", where("state"), st, want.State)
				}
			}
		})
	}
}
