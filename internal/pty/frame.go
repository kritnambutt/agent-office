package pty

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// Frame is the part of a screen a browser draws a worker's monitor from (a 'screen' message): the
// rows that changed, as runs of text in one style.
type Frame struct {
	Cols, Rows int
	Lines      map[string][]protocol.Run
	Full       bool
	Cursor     [2]int
}

func runColor(c any) float64 {
	switch v := c.(type) {
	case nil:
		return -1
	case ansi.BasicColor:
		return float64(v)
	case ansi.IndexedColor:
		return float64(v)
	case interface{ RGBA() (r, g, b, a uint32) }:
		r, g, b, _ := v.RGBA()
		return float64(shared.RGBFlag | int(r>>8)<<16 | int(g>>8)<<8 | int(b>>8))
	}
	return -1
}

// Frame is the screen's rows that differ from last (every row when its size changed), as
// src/server/workers/terminal.ts's snapshotScreen makes them, and remembers them in last. Nil when
// nothing changed.
func (s *Screen) Frame(last *[]string) *Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	full := len(*last) != s.rows
	if full {
		*last = make([]string, s.rows)
	}
	f := &Frame{Cols: s.cols, Rows: s.rows, Lines: map[string][]protocol.Run{}, Full: full}
	changed := false
	for y := 0; y < s.rows; y++ {
		runs := []protocol.Run{}
		for x := 0; x < s.cols; x++ {
			c := s.e.CellAt(x, y)
			ch, width := " ", 1
			var fg, bg float64 = -1, -1
			flags := 0
			if c != nil {
				width = c.Width
				if c.Content != "" {
					ch = c.Content
				}
				fg, bg = runColor(c.Style.Fg), runColor(c.Style.Bg)
				if c.Style.Attrs&uv.AttrBold != 0 {
					flags |= shared.FlagBold
				}
				if c.Style.Attrs&uv.AttrReverse != 0 {
					flags |= shared.FlagInverse
				}
				if c.Style.Attrs&uv.AttrFaint != 0 {
					flags |= shared.FlagDim
				}
			}
			if width == 0 {
				continue
			}
			if n := len(runs); n > 0 && runs[n-1].V1 == fg && runs[n-1].V2 == bg && runs[n-1].V3 == float64(flags) {
				runs[n-1].V0 += ch
			} else {
				runs = append(runs, protocol.Run{V0: ch, V1: fg, V2: bg, V3: float64(flags)})
			}
		}
		// Trailing default-styled whitespace is left out, to keep frames small.
		for len(runs) > 0 {
			r := &runs[len(runs)-1]
			if r.V2 != -1 || int(r.V3)&shared.FlagInverse != 0 {
				break
			}
			if t := strings.TrimRightFunc(r.V0, unicode.IsSpace); t != "" {
				r.V0 = t
				break
			}
			runs = runs[:len(runs)-1]
		}
		key, _ := json.Marshal(runs)
		if full || (*last)[y] != string(key) {
			f.Lines[strconv.Itoa(y)] = runs
			(*last)[y] = string(key)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	p := s.e.CursorPosition()
	f.Cursor = [2]int{p.X, p.Y}
	return f
}

// ScreenText is the text on the screen, a line a row, without trailing spaces.
func (s *Screen) ScreenText() string {
	g := s.Grid()
	lines := make([]string, len(g.Screen))
	for i, r := range g.Screen {
		lines[i] = Text(r)
	}
	return strings.Join(lines, "\n")
}
