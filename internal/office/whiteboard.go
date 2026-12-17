package office

// The whiteboard on every floor: who's drawing, and what they draw (src/server/ws/handlers/whiteboard.ts),
// and the pictures on it (/api/whiteboard/file).

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/kritnambutt/agent-office/internal/httpapi"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
	"github.com/kritnambutt/agent-office/internal/toys"
)

func init() {
	handle(map[string]handler{
		"wb.open":    wbOpenOrClose,
		"wb.close":   wbOpenOrClose,
		"wb.update":  wbUpdate,
		"wb.pointer": wbPointer,
	})
}

// wbView is a floor's whiteboard for whoever arrives: every element as it was drawn.
type wbView struct {
	Elements []toys.Element `json:"elements"`
	People   []string       `json:"people"`
}

type wbUpdateMsg struct {
	T        string         `json:"t"`
	Elements []toys.Element `json:"elements"`
}

// drawing is who has floor f's whiteboard open.
func (o *Office) drawing(f *Floor) []string {
	people := []string{}
	for _, c := range o.clients {
		if c.drawing && o.floorOf(c) == f {
			people = append(people, c.id)
		}
	}
	return people
}

func (o *Office) drawingChanged(f *Floor) {
	if f != nil {
		o.toFloor(f, protocol.WbPeopleMsg{T: "wb.people", People: o.drawing(f)}, false)
	}
}

func wbOpenOrClose(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	open := msg["t"] == "wb.open" && f != nil
	if open == c.drawing {
		return
	}
	c.drawing = open
	o.drawingChanged(f)
}

func wbUpdate(o *Office, c *Client, msg Msg) {
	f := o.here(c)
	if f == nil {
		return
	}
	var raw []json.RawMessage
	for _, item := range asList(msg["elements"]) {
		if b, err := json.Marshal(item); err == nil {
			raw = append(raw, b)
		}
	}
	accepted, why := f.whiteboard.Apply(raw)
	if len(accepted) > 0 {
		o.toNeighbors(c, wbUpdateMsg{T: "wb.update", Elements: accepted}, false)
	}
	if why != "" {
		o.warn(c, why)
	}
}

func wbPointer(o *Office, c *Client, msg Msg) {
	if !c.drawing || !c.throttle("wb.pointer", 25*time.Millisecond, time.Now()) {
		return
	}
	p := protocol.ServerWbPointerMsg{T: "wb.pointer", Id: c.id, X: num(msg["x"]), Y: num(msg["y"]), Tool: "pointer", Button: "up"}
	if msg["tool"] == "laser" {
		p.Tool = "laser"
	}
	if msg["button"] == "down" {
		p.Button = "down"
	}
	if list, ok := msg["selected"].([]any); ok {
		p.Selected = []string{}
		for _, s := range list {
			if id, ok := s.(string); ok && len(p.Selected) < 200 {
				p.Selected = append(p.Selected, str(id, 100))
			}
		}
	}
	data := encode(p)
	for _, other := range o.clients {
		if other != c && other.drawing && samePtr(other.peer.Floor, c.peer.Floor) {
			other.send(data, true)
		}
	}
}

// whiteboardLeft: the whiteboard downstairs stays downstairs. It says what to tell the floor they
// left, once they're off it.
func (o *Office) whiteboardLeft(c *Client, f *Floor) []func() {
	if !c.drawing {
		return nil
	}
	c.drawing = false
	return []func(){func() { o.drawingChanged(f) }}
}

// serveWhiteboardFile is /api/whiteboard/file?floor=&id=: a picture on the whiteboard (GET), or
// one put on it (POST). Their ids are hashes of what's in them, so they never change.
func (o *Office) serveWhiteboardFile(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	o.mu.Lock()
	f := o.floor(q.Get("floor"))
	o.mu.Unlock()
	if f == nil {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such floor"})
		return
	}
	if r.Method == http.MethodGet {
		file, ok := f.whiteboard.File(q.Get("id"))
		if !ok {
			httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such picture"})
			return
		}
		w.Header().Set("cache-control", "private, max-age=31536000, immutable")
		httpapi.Send(w, http.StatusOK, file)
		return
	}
	if r.Method != http.MethodPost {
		httpapi.Send(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}
	if !httpapi.SameOrigin(r, o.cfg) {
		httpapi.Send(w, http.StatusForbidden, map[string]string{"error": "Forbidden"})
		return
	}
	body, err := httpapi.ReadBody(r, shared.WbMaxFileBytes+4096)
	if err != nil {
		if errors.Is(err, httpapi.ErrTooLarge) {
			httpapi.Send(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "That picture is too big for the whiteboard"})
		} else {
			httpapi.Send(w, http.StatusBadRequest, map[string]string{"error": "Bad request"})
		}
		return
	}
	if !json.Valid(body) {
		httpapi.Send(w, http.StatusBadRequest, map[string]string{"error": "Bad request"})
		return
	}
	if why := f.whiteboard.AddFile(body); why != "" {
		httpapi.Send(w, http.StatusBadRequest, map[string]string{"error": why})
		return
	}
	httpapi.Send(w, http.StatusOK, map[string]bool{"ok": true})
}
