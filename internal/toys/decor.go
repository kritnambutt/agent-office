package toys

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// Decor is the pictures on a floor's walls, saved in decor.json (src/server/decor.ts). The
// office's lock guards it.
type Decor struct {
	items []protocol.Decoration
	file  string
}

func OpenDecor(dataDir string) *Decor {
	d := &Decor{items: []protocol.Decoration{}, file: filepath.Join(dataDir, "decor.json")}
	d.load()
	return d
}

func (d *Decor) List() []protocol.Decoration { return append([]protocol.Decoration{}, d.items...) }

// Add hangs a picture, or says why it can't.
func (d *Decor) Add(input any, by string) (protocol.Decoration, string) {
	if len(d.items) >= shared.MaxDecor {
		return protocol.Decoration{}, "The walls are full (200 pictures). Take one down first."
	}
	p, why := SanitizePlacement(input)
	if why != "" {
		return protocol.Decoration{}, why
	}
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	p.Id, p.By, p.At = hex.EncodeToString(b), by, float64(time.Now().UnixMilli())
	d.items = append(d.items, p)
	d.save()
	return p, ""
}

// Update changes any part of a picture's placement; what the patch leaves out stays as it was.
func (d *Decor) Update(id string, patch any) (protocol.Decoration, string) {
	for i, it := range d.items {
		if it.Id != id {
			continue
		}
		merged := placementOf(it)
		if m, ok := patch.(map[string]any); ok {
			for k, v := range m {
				merged[k] = v
			}
		}
		p, why := SanitizePlacement(merged)
		if why != "" {
			return protocol.Decoration{}, why
		}
		p.Id, p.By, p.At = it.Id, it.By, it.At
		d.items[i] = p
		d.save()
		return p, ""
	}
	return protocol.Decoration{}, "Someone already took that picture down"
}

// Remove takes a picture down; false when it's already gone.
func (d *Decor) Remove(id string) (protocol.Decoration, bool) {
	for i, it := range d.items {
		if it.Id == id {
			d.items = append(d.items[:i:i], d.items[i+1:]...)
			d.save()
			return it, true
		}
	}
	return protocol.Decoration{}, false
}

// placementOf is a picture's placement as a client would send it.
func placementOf(it protocol.Decoration) map[string]any {
	m := map[string]any{"url": it.Url, "wall": string(it.Wall), "u": it.U, "y": it.Y, "w": it.W, "h": it.H, "frame": it.Frame}
	if it.Title != nil {
		m["title"] = *it.Title
	}
	return m
}

func (d *Decor) load() {
	b, err := os.ReadFile(d.file)
	if err != nil {
		return
	}
	var saved []map[string]any
	if json.Unmarshal(b, &saved) != nil {
		// A broken file just means bare walls.
		return
	}
	for _, s := range saved {
		p, why := SanitizePlacement(s)
		id, ok := s["id"].(string)
		if why != "" || !ok {
			continue
		}
		p.Id, p.By, p.At = id, "?", float64(time.Now().UnixMilli())
		if by, ok := s["by"].(string); ok {
			p.By = by
		}
		if at, ok := s["at"].(float64); ok {
			p.At = at
		}
		d.items = append(d.items, p)
	}
}

func (d *Decor) save() {
	b, _ := json.MarshalIndent(d.items, "", "  ")
	_ = os.WriteFile(d.file, b, 0o600)
}

// CheckImageURL is a link someone wants to hang, tidied, or why it won't do (checkImageUrl in
// src/shared/decor.ts).
func CheckImageURL(raw any) (string, string) {
	return webLink(raw, "Paste a link to an image", "Only http and https links can hang on the wall")
}

var controls = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// SanitizePlacement checks and tidies a placement from a client: moves it onto its wall, or says
// why it can't hang (sanitizePlacement in src/shared/decor.ts).
func SanitizePlacement(x any) (protocol.Decoration, string) {
	o, _ := x.(map[string]any)
	link, why := CheckImageURL(o["url"])
	if why != "" {
		return protocol.Decoration{}, why
	}
	wall, _ := o["wall"].(string)
	if _, ok := shared.DecorZones[wall]; !ok {
		return protocol.Decoration{}, "Pick a wall to hang it on"
	}
	n := func(v any) float64 {
		f, ok := v.(float64)
		if !ok || math.IsInf(f, 0) {
			return math.NaN()
		}
		return f
	}
	w, h, u, y := n(o["w"]), n(o["h"]), n(o["u"]), n(o["y"])
	if math.IsNaN(w) || math.IsNaN(h) || math.IsNaN(u) || math.IsNaN(y) || w <= 0 || h <= 0 {
		return protocol.Decoration{}, "That picture has no size"
	}
	w, h = pictureSize(max(w, h), w/h)
	au, ay, ok := clampToWall(wall, u, y, w, h)
	if !ok {
		return protocol.Decoration{}, "That picture is too big for the wall"
	}
	p := protocol.Decoration{Url: link, Wall: protocol.WallId(wall), U: round3(au), Y: round3(ay), W: round3(w), H: round3(h)}
	if t, ok := o["title"].(string); ok {
		if t = cut(strings.TrimSpace(controls.ReplaceAllString(t, " ")), 80); t != "" {
			p.Title = &t
		}
	}
	if f, ok := o["frame"].(float64); ok && f == math.Trunc(f) && f >= 0 && f < shared.Frames {
		p.Frame = f
	}
	return p, ""
}

// round3 is Math.round(v * 1000) / 1000.
func round3(v float64) float64 { return math.Floor(v*1000+0.5) / 1000 }

func clamp(v, lo, hi float64) float64 { return math.Min(hi, math.Max(lo, v)) }

func pictureSize(size, aspect float64) (float64, float64) {
	a := 1.0
	if !math.IsNaN(aspect) && !math.IsInf(aspect, 0) && aspect > 0 {
		a = clamp(aspect, 0.2, 5)
	}
	s := clamp(size, shared.PictureMin, shared.PictureMax)
	w, h := s*a, s
	if a >= 1 {
		w, h = s, s/a
	}
	maxH := shared.WallHeight - shared.DecorFloorGap - shared.DecorCeilingGap - 2*shared.FrameBorder
	if h > maxH {
		w *= maxH / h
		h = maxH
	}
	return w, h
}

// clampToWall slides a w×h picture the least it takes for its whole frame to be on one stretch of
// wall, or says it's too big for any.
func clampToWall(wall string, u, y, w, h float64) (float64, float64, bool) {
	hw, hh := w/2+shared.FrameBorder, h/2+shared.FrameBorder
	var bu, by float64
	best := math.Inf(1)
	found := false
	for _, z := range shared.DecorZones[wall] {
		u0, u1 := z[0]+shared.DecorCornerGap+hw, z[1]-shared.DecorCornerGap-hw
		y0, y1 := z[2]+shared.DecorFloorGap+hh, z[3]-shared.DecorCeilingGap-hh
		if u0 > u1+1e-9 || y0 > y1+1e-9 {
			continue
		}
		au, ay := clamp(u, u0, math.Max(u0, u1)), clamp(y, y0, math.Max(y0, y1))
		if d := (au-u)*(au-u) + (ay-y)*(ay-y); d < best {
			bu, by, best, found = au, ay, d, true
		}
	}
	return bu, by, found
}
