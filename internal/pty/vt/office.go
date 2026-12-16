package vt

import (
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// What the office's snapshots read that upstream keeps unexported. Not in upstream.

// ModeSet reports whether mode is on.
func (e *Emulator) ModeSet(mode ansi.Mode) bool {
	return e.isModeSet(mode)
}

// MainCellAt is the cell at x, y of the main screen, also while the alternate one is up.
func (e *Emulator) MainCellAt(x, y int) *uv.Cell {
	return e.scrs[0].CellAt(x, y)
}

// NoAltScrollback stops keeping lines that scroll off the alternate screen, which nothing
// reads: xterm.js has no scrollback there.
func (e *Emulator) NoAltScrollback() {
	e.scrs[1].SetScrollback(nil)
}

// ResizeLikeXterm resizes the way xterm.js does where its rows change. When a screen's cursor
// would fall off the bottom, lines go off its top instead (the main screen's into the
// scrollback); when the screens grow with the main screen's cursor on its last row, lines come
// back from the scrollback at the top. It doesn't rewrap lines to a new width as xterm.js does.
func (e *Emulator) ResizeLikeXterm(w, h int) {
	oldH := e.Height()
	_, mainY := e.scrs[0].CursorPosition()
	for i := range e.scrs {
		scr := &e.scrs[i]
		x, y := scr.CursorPosition()
		if y < h {
			continue
		}
		n := y - h + 1
		scr.scroll = scr.buf.Bounds()
		scr.deleteLines(0, n)
		scr.setCursor(x, y-n, false)
	}
	e.Resize(w, h)
	if h > oldH && mainY == oldH-1 {
		e.pullBack(h - oldH)
	}
}

// pullBack moves up to n of the newest scrollback lines back onto the top of the main screen,
// pushing its rows down so the bottom n fall off, and moves its cursor down with them.
func (e *Emulator) pullBack(n int) {
	scr := &e.scrs[0]
	n = min(n, scr.scrollback.Len(), scr.Height())
	if n <= 0 {
		return
	}
	x, y := scr.CursorPosition()
	scr.insertLines(0, n)
	for i := n - 1; i >= 0; i-- {
		line := scr.scrollback.popNewest()
		for cx := 0; cx < len(line) && cx < scr.Width(); cx++ {
			c := line[cx]
			scr.SetCell(cx, i, &c)
		}
	}
	scr.setCursor(x, y+n, false)
}

// popNewest takes the newest line out of the scrollback.
func (s *Scrollback) popNewest() uv.Line {
	if s.Len() == 0 {
		return nil
	}
	if s.head != 0 {
		// A full ring: put it in order first.
		s.lines = append(make([]uv.Line, 0, cap(s.lines)), s.Lines()...)
		s.head = 0
	}
	last := s.lines[len(s.lines)-1]
	s.lines = s.lines[:len(s.lines)-1]
	s.pushed--
	return last
}

// Pushed is how many lines the main screen has ever pushed to its scrollback, less those taken back:
// a line's number counted that way stays the same as old lines drop off the top.
func (e *Emulator) Pushed() int {
	if sb := e.Scrollback(); sb != nil {
		return sb.pushed
	}
	return 0
}

// VerticalMargins are the active screen's scroll region, rows top to bottom (exclusive).
func (e *Emulator) VerticalMargins() (top, bottom int) {
	r := e.scr.ScrollRegion()
	return r.Min.Y, r.Max.Y
}
