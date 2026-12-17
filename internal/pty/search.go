package pty

import (
	"strings"

	"github.com/kritnambutt/agent-office/internal/search"
)

// Hit is a line of a terminal holding what was searched for: Row is where it starts in its
// buffer (the scrollback and the screen, or the alternate screen), Rows how long that buffer is.
type Hit struct {
	Text string `json:"text"`
	Row  int    `json:"row"`
	Rows int    `json:"rows"`
}

type logical struct {
	row  int
	text string
}

// lines are a buffer's rows as they were printed. The emulator doesn't keep which rows the
// terminal wrapped, so a row filled to its last column is taken to go on into the next.
func lines(rows [][]Cell) []logical {
	var out []logical
	wrapped := false
	for y, r := range rows {
		full := false
		if n := len(r); n > 0 {
			last := r[n-1]
			// Or the right half of a wide character.
			full = (last.Ch != "" && last.Ch != " ") || (last.W == 0 && n > 1 && r[n-2].Ch != "")
		}
		text := Text(r)
		if wrapped && len(out) > 0 {
			out[len(out)-1].text += text
		} else {
			out = append(out, logical{row: y, text: text})
		}
		wrapped = full
	}
	return out
}

// Search is the lines of the terminal holding needle (a search.Key), newest first, one per
// distinct line: a full-screen program's screen first, then the scrollback.
func (s *Screen) Search(needle string, limit int) (hits []Hit, more bool) {
	s.mu.Lock()
	var buffers [][][]Cell
	if s.e.IsAltScreen() {
		buffers = append(buffers, s.rowsOf(s.e.CellAt), append(s.scrollback(), s.rowsOf(s.e.MainCellAt)...))
	} else {
		buffers = append(buffers, append(s.scrollback(), s.rowsOf(s.e.CellAt)...))
	}
	s.mu.Unlock()
	seen := map[string]bool{}
	for _, buf := range buffers {
		ls := lines(buf)
		for i := len(ls) - 1; i >= 0; i-- {
			key := search.Key(ls[i].text)
			// A TUI redraws the same line over and over (a status bar, a prompt box): show it once.
			if !strings.Contains(key, needle) || seen[key] {
				continue
			}
			if len(hits) == limit {
				return hits, true
			}
			seen[key] = true
			hits = append(hits, Hit{Text: search.Snippet(ls[i].text, needle, 180), Row: ls[i].row, Rows: len(buf)})
		}
	}
	return hits, false
}
