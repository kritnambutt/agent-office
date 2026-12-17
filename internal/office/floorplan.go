package office

// A floor's own layout on top of the office everyone shares: the signs hung over its desks, and how
// far its back office is built out (src/server/floorplan.ts, src/shared/floorplan.ts and
// src/server/ws/handlers/plan.ts). Saved in the floor's data folder as floorplan.json.

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/workers"
)

func init() {
	handle(map[string]handler{
		"desk.label":   deskLabel,
		"floor.expand": floorExpand,
		"floor.shrink": floorShrink,
	})
}

// wingRows is how many rows the back office can be built out (WING.rows).
const wingRows = 2

// maxLabel is the longest a sign's text may be, in characters.
const maxLabel = 32

// signColors is what a sign can be painted (SIGN_COLORS).
var signColors = []string{"#2b2d42", "#ef476f", "#f78c6b", "#ffd166", "#06d6a0", "#118ab2", "#9b5de5"}

// canLabel says whether a desk can have a sign: the room's and the back office's, not the bean bags,
// kiosks or meeting chairs.
func canLabel(deskID string) bool {
	s, ok := workers.SeatByID(deskID)
	return ok && !s.Beanbag && s.Station == "" && !s.Room
}

// cleanLabel is a sign's text as it's hung: one line, no control characters, at most maxLabel characters.
func cleanLabel(v any) string {
	text, ok := v.(string)
	if !ok {
		return ""
	}
	var b strings.Builder
	space := false
	for _, r := range text {
		if r <= 0x1f || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029 || unicode.IsSpace(r) || r == 0xfeff {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	runes := []rune(b.String())
	if len(runes) > maxLabel {
		runes = runes[:maxLabel]
	}
	return jsTrim(string(runes))
}

// signColor is the paint a sign asked for, or the first one when it's none of signColors.
func signColor(v any) string {
	for _, c := range signColors {
		if v == c {
			return c
		}
	}
	return signColors[0]
}

// floorPlan is a floor's plan, as floorplan.json keeps it. Its own lock guards it, since hiring
// asks how far the back office goes from the workers' side.
type floorPlan struct {
	file string
	mu   sync.Mutex
	plan protocol.FloorPlan
}

func openFloorPlan(dataDir string) *floorPlan {
	p := &floorPlan{file: filepath.Join(dataDir, "floorplan.json")}
	var raw any
	if b, err := os.ReadFile(p.file); err == nil {
		// A broken file just means the office as it comes.
		_ = json.Unmarshal(b, &raw)
	}
	p.plan = cleanPlan(raw)
	return p
}

// cleanPlan is what's valid of a plan read back from disk.
func cleanPlan(raw any) protocol.FloorPlan {
	r, _ := raw.(map[string]any)
	plan := protocol.FloorPlan{Labels: map[string]protocol.DeskLabel{}}
	if w, ok := r["wing"].(float64); ok {
		plan.Wing = math.Max(0, math.Min(wingRows, math.Floor(w)))
	}
	labels, _ := r["labels"].(map[string]any)
	for id, l := range labels {
		s, ok := l.(map[string]any)
		if !canLabel(id) || !ok {
			continue
		}
		text := cleanLabel(s["text"])
		if text == "" {
			continue
		}
		label := protocol.DeskLabel{Text: text, Color: signColor(s["color"]), By: "?"}
		if by, ok := s["by"].(string); ok {
			label.By = by
		}
		if at, ok := s["at"].(float64); ok {
			label.At = at
		}
		plan.Labels[id] = label
	}
	return plan
}

func (p *floorPlan) state() protocol.FloorPlan {
	p.mu.Lock()
	defer p.mu.Unlock()
	labels := make(map[string]protocol.DeskLabel, len(p.plan.Labels))
	for k, v := range p.plan.Labels {
		labels[k] = v
	}
	return protocol.FloorPlan{Wing: p.plan.Wing, Labels: labels}
}

func (p *floorPlan) wing() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return int(p.plan.Wing)
}

func (p *floorPlan) save() {
	// Disk issues shouldn't take the office down.
	_ = writeJSON(p.file, p.plan)
}

// label hangs a sign over a desk, or takes it down (no text): the sign it hung and the one it
// replaced, for the toast, or why it couldn't.
func (p *floorPlan) label(deskID string, text, color any, by string) (label, old *protocol.DeskLabel, why string) {
	if !canLabel(deskID) {
		return nil, nil, "Only a desk can have a sign over it"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	clean := cleanLabel(text)
	if was, ok := p.plan.Labels[deskID]; ok {
		old = &was
	}
	if clean == "" {
		if old != nil {
			delete(p.plan.Labels, deskID)
			p.save()
		}
		return nil, old, ""
	}
	label = &protocol.DeskLabel{Text: clean, Color: signColor(color), By: by, At: nowMs()}
	p.plan.Labels[deskID] = *label
	p.save()
	return label, old, ""
}

// expand knocks the back office out another row: the desks that came with it, or why not.
func (p *floorPlan) expand() ([]workers.Seat, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.plan.Wing >= wingRows {
		return nil, "The back office can't go back any further"
	}
	p.plan.Wing++
	p.save()
	return workers.WingSeats(int(p.plan.Wing)), ""
}

// shrink walls up the back office's last row, unless someone's working there (taken): what went, or why not.
func (p *floorPlan) shrink(taken func(deskID string) bool) ([]workers.Seat, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.plan.Wing <= 0 {
		return nil, "There is no back office to wall up"
	}
	desks := workers.WingSeats(int(p.plan.Wing))
	for _, d := range desks {
		if taken(d.ID) {
			return nil, "Someone's at " + d.Label + " back there: send them home first"
		}
	}
	p.plan.Wing--
	p.save()
	return desks, ""
}

type planMsg struct {
	T    string             `json:"t"`
	Plan protocol.FloorPlan `json:"plan"`
}

// planChanged: the floor's signs or back office changed. Its people see it, and everyone sees the
// building's outside change.
func (o *Office) planChanged(f *Floor) {
	o.toFloor(f, planMsg{"plan", f.plan.state()}, false)
	o.floorsChanged()
}

func seatLabels(seats []workers.Seat) string {
	names := make([]string, len(seats))
	for i, s := range seats {
		names[i] = s.Label
	}
	return strings.Join(names, " and ")
}

func deskLabel(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	deskID := str(msg["deskId"], 32)
	label, old, why := f.plan.label(deskID, msg["text"], msg["color"], who)
	if why != "" {
		o.warn(c, why)
		return
	}
	if label == nil && old == nil {
		return
	}
	o.planChanged(f)
	desk := "a desk"
	if s, ok := workers.SeatByID(deskID); ok {
		desk = s.Label
	}
	switch {
	case label != nil && (old == nil || label.Text != old.Text):
		o.toastFloor(f, "🪧 "+who+" hung a sign over "+desk+": “"+label.Text+"”", "info")
	case label == nil:
		o.toastFloor(f, "🪧 "+who+" took the “"+old.Text+"” sign down from "+desk, "info")
	}
}

func floorExpand(o *Office, c *Client, _ Msg) {
	f := o.here(c)
	if f == nil {
		return
	}
	seats, why := f.plan.expand()
	if why != "" {
		o.warn(c, why)
		return
	}
	o.planChanged(f)
	o.toastFloor(f, "🔨 "+c.peer.Name+" knocked out the back wall: "+seatLabels(seats)+" are ready for workers", "info")
}

func floorShrink(o *Office, c *Client, _ Msg) {
	f := o.here(c)
	if f == nil {
		return
	}
	seats, why := f.plan.shrink(f.workers.DeskOccupied)
	if why != "" {
		o.warn(c, why)
		return
	}
	o.planChanged(f)
	o.toastFloor(f, "🧱 "+c.peer.Name+" walled the back office back up, and "+seatLabels(seats)+" went with it", "info")
}
