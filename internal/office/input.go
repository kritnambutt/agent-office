package office

// Coercing what a browser sends into what the office works with, as src/server/office/input.ts
// does: a message's fields are whatever the page (or anyone else) put there, so every one is checked
// before it's used. A message is decoded as JSON.parse would, into a map of any.

import (
	"errors"
	"math"
	"math/rand/v2"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/httpapi"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// Msg is a message from a browser, as JSON.parse makes it.
type Msg map[string]any

// str is a field as a string of at most max UTF-16 units, or "" when it isn't one.
func str(v any, max int) string { return httpapi.Str(v, max) }

// num is a field as a finite number, or 0.
func num(v any) float64 {
	f, ok := v.(float64)
	if !ok || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0
	}
	return f
}

// truthy is JavaScript's !!v.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

// isInt is Number.isInteger.
func isInt(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return int(f), true
}

// jsTrim is String.prototype.trim: JavaScript's whitespace and line terminators, at both ends.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
			return true
		}
		return r >= 0x2000 && r <= 0x200a
	})
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// isColor is COLOR_RE: a #rrggbb colour.
func isColor(v any) bool {
	s, ok := v.(string)
	return ok && colorRe.MatchString(s)
}

// spot is where someone stands in the building, and which way they face.
type spot struct{ X, Y, Z, RotY float64 }

// elevatorSpot is somewhere in the elevator's car, spread out a little so people don't stand in each other.
func elevatorSpot() spot {
	return spot{
		X: shared.ElevatorX + (rand.Float64()-0.5)*0.7,
		Z: (shared.ElevatorCarMinZ+shared.ElevatorCarMaxZ)/2 + (rand.Float64()-0.5)*0.6,
	}
}

// arrivalSpot is where someone going to another floor says they arrive (see floor.go), or nil (the elevator).
func arrivalSpot(at any) *spot {
	a, ok := at.(map[string]any)
	if !ok {
		return nil
	}
	clamp := func(v any, lo, hi float64) float64 { return math.Min(hi, math.Max(lo, num(v))) }
	// Down on the street from a floor high up, the street is a long way down.
	return &spot{X: clamp(a["x"], -60, 60), Y: clamp(a["y"], shared.LowestStreet, 10), Z: clamp(a["z"], -60, 60), RotY: num(a["rotY"])}
}

// spotFrom is the spot someone coming back in says they were standing in (see Net.connect), if they say.
func spotFrom(q url.Values) *spot {
	n := func(k string) float64 {
		if q.Get(k) == "" {
			return math.NaN()
		}
		return jsNumber(q.Get(k))
	}
	x, y, z, rotY := n("x"), n("y"), n("z"), n("rotY")
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(z) || math.IsInf(z, 0) {
		return nil
	}
	return arrivalSpot(map[string]any{"x": x, "y": y, "z": z, "rotY": rotY})
}

// jsNumber is Number(s) for a query parameter: NaN when it isn't a number.
func jsNumber(s string) float64 {
	t := jsTrim(s)
	switch t {
	case "":
		return 0
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(t) > 2 && t[0] == '0' {
		base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[t[1]]
		if base != 0 {
			v, err := strconv.ParseUint(t[2:], base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(v)
		}
	}
	if strings.IndexFunc(t, func(r rune) bool { return !(r >= '0' && r <= '9' || strings.ContainsRune(".eE+-", r)) }) >= 0 {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return math.NaN()
	}
	return f
}

// utf16Units is s as JavaScript sees it: UTF-16 code units.
func utf16Units(s string) []uint16 { return utf16.Encode([]rune(s)) }

// lookFromSeed is a look picked from a seed, for people who haven't chosen one (src/shared/avatar.ts).
func lookFromSeed(seed string) protocol.Look {
	h := uint32(2166136261)
	for _, u := range utf16Units(seed) {
		h = (h ^ uint32(u)) * 16777619
	}
	return protocol.Look{Skin: float64(h % shared.SkinTones), Hair: float64((h >> 3) % shared.HairColors), Style: float64((h >> 7) % shared.HairStyles)}
}

// sanitizeLook keeps each part of x that's a valid choice, and fallback's for the rest.
func sanitizeLook(x any, fallback protocol.Look) protocol.Look {
	o, _ := x.(map[string]any)
	idx := func(v any, n int, d float64) float64 {
		if i, ok := isInt(v); ok && i >= 0 && i < n {
			return float64(i)
		}
		return d
	}
	return protocol.Look{Skin: idx(o["skin"], shared.SkinTones, fallback.Skin), Hair: idx(o["hair"], shared.HairColors, fallback.Hair), Style: idx(o["style"], shared.HairStyles, fallback.Style)}
}

// queryInt is intParam in connection.ts: a query parameter as a number, or nil when it's not there.
func queryInt(q url.Values, k string) any {
	if q.Get(k) == "" {
		return nil
	}
	return jsNumber(q.Get(k))
}
