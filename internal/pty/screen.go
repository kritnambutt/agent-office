// Package pty runs workers' terminals: a copy of each screen the office can hand a browser
// (Screen), the host process that keeps terminals alive across office restarts (Host), and the
// office's side of it (Client).
package pty

import (
	"fmt"
	"image/color"
	"strings"
	"sync"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/kritnambutt/agent-office/internal/pty/vt"
)

// Scrollback is how many lines of history a screen keeps, as src/server/ptys.ts.
const Scrollback = 3000

// Screen is a headless terminal: what a program wrote, as a browser's xterm.js would show it.
// It is safe for concurrent use.
type Screen struct {
	mu    sync.Mutex
	e     *vt.Emulator
	cols  int
	rows  int
	title string
	busy  bool
}

// NewScreen is an empty screen of the given size.
func NewScreen(cols, rows int) *Screen {
	s := &Screen{e: vt.NewEmulator(cols, rows), cols: cols, rows: rows}
	s.e.SetScrollbackSize(Scrollback)
	s.e.NoAltScrollback()
	s.e.SetCallbacks(vt.Callbacks{Title: func(t string) { s.title = t }})
	// Claude Code reports progress with OSC 9;4: a state of 0 is done, anything else busy.
	s.e.RegisterOscHandler(9, func(data []byte) bool {
		if p, ok := strings.CutPrefix(string(data), "9;4;"); ok && p != "" && p[0] >= '0' && p[0] <= '9' {
			s.busy = p[0] != '0'
		}
		return true
	})
	// Replies to queries (DA, XTVERSION...) land in the emulator's input pipe. The browser's own
	// terminal answers those, so they're dropped here, but a pipe nobody reads blocks Write.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := s.e.Read(buf); err != nil {
				return
			}
		}
	}()
	return s
}

// Write puts a program's output on the screen.
func (s *Screen) Write(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.e.Write(p)
}

// Resize changes the screen's size the way xterm.js does, except that lines aren't rewrapped
// to a new width (vt.Emulator.ResizeLikeXterm).
func (s *Screen) Resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cols < 1 || rows < 1 || (cols == s.cols && rows == s.rows) {
		return
	}
	s.e.ResizeLikeXterm(cols, rows)
	s.cols, s.rows = cols, rows
}

// Size is the screen's columns and rows.
func (s *Screen) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

// Title is the last window title the program set.
func (s *Screen) Title() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.title
}

// Busy is the program's last OSC 9;4 progress report: working or not.
func (s *Screen) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy
}

// Close frees the screen.
func (s *Screen) Close() {
	_ = s.e.Close()
}

// Cell is one cell of a screen. Colours are "d" (default), "p:N" (palette) or "rgb:rrggbb";
// flags are b(old) d(im) i(talic) u(nderline) r(everse) s(trike) h(idden).
type Cell struct {
	Ch    string // "" for an empty cell and the right half of a wide character
	W     int    // 0 for the right half of a wide character
	Fg    string
	Bg    string
	Flags string
	Link  string // OSC 8 hyperlink
}

// Grid is what a screen holds at one moment.
type Grid struct {
	Cols, Rows int
	Alt        bool
	Cursor     [2]int // x, y
	Title      string
	Screen     [][]Cell
	Scrollback []string // text, oldest first
}

func colorName(col color.Color) string {
	switch v := col.(type) {
	case nil:
		return "d"
	case ansi.BasicColor:
		return fmt.Sprintf("p:%d", int(v))
	case ansi.IndexedColor:
		return fmt.Sprintf("p:%d", int(v))
	default:
		r, g, b, _ := col.RGBA()
		return fmt.Sprintf("rgb:%02x%02x%02x", r>>8, g>>8, b>>8)
	}
}

func toCell(c *uv.Cell) Cell {
	if c == nil {
		return Cell{W: 1, Fg: "d", Bg: "d"}
	}
	var f strings.Builder
	a := c.Style.Attrs
	if a&uv.AttrBold != 0 {
		f.WriteByte('b')
	}
	if a&uv.AttrFaint != 0 {
		f.WriteByte('d')
	}
	if a&uv.AttrItalic != 0 {
		f.WriteByte('i')
	}
	if c.Style.Underline != uv.UnderlineNone || c.Link.URL != "" {
		f.WriteByte('u')
	}
	if a&uv.AttrReverse != 0 {
		f.WriteByte('r')
	}
	if a&uv.AttrStrikethrough != 0 {
		f.WriteByte('s')
	}
	if a&uv.AttrConceal != 0 {
		f.WriteByte('h')
	}
	ch := c.Content
	if ch == " " {
		ch = ""
	}
	return Cell{Ch: ch, W: c.Width, Fg: colorName(c.Style.Fg), Bg: colorName(c.Style.Bg), Flags: f.String(), Link: c.Link.URL}
}

func (s *Screen) rowsOf(at func(x, y int) *uv.Cell) [][]Cell {
	rows := make([][]Cell, s.rows)
	for y := range rows {
		rows[y] = make([]Cell, s.cols)
		for x := range rows[y] {
			rows[y][x] = toCell(at(x, y))
		}
	}
	return rows
}

func (s *Screen) scrollback() [][]Cell {
	n := s.e.ScrollbackLen()
	out := make([][]Cell, n)
	for y := range out {
		out[y] = make([]Cell, s.cols)
		for x := range out[y] {
			out[y][x] = toCell(s.e.ScrollbackCellAt(x, y))
		}
	}
	return out
}

// Text is a row as plain text, without trailing spaces.
func Text(row []Cell) string {
	var b strings.Builder
	for _, c := range row {
		switch {
		case c.W == 0 && c.Ch == "":
		case c.Ch == "":
			b.WriteByte(' ')
		default:
			b.WriteString(c.Ch)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// Grid is the screen as it is now.
func (s *Screen) Grid() Grid {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.e.CursorPosition()
	g := Grid{Cols: s.cols, Rows: s.rows, Alt: s.e.IsAltScreen(), Cursor: [2]int{p.X, p.Y}, Title: s.title, Screen: s.rowsOf(s.e.CellAt)}
	for _, r := range s.scrollback() {
		g.Scrollback = append(g.Scrollback, Text(r))
	}
	return g
}

// Mark is a line of a screen's output, counted from its first: it stays on that line as the
// scrollback fills and drops old lines, as an xterm.js marker does.
type Mark int

// Mark is the line the cursor is on now.
func (s *Screen) Mark() Mark {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Mark(s.e.Pushed() + s.e.CursorPosition().Y)
}

// TextFrom is the text on the screen from mark down, a line a row, without trailing spaces: all of
// it when mark has scrolled off, or the alternate screen is up.
func (s *Screen) TextFrom(mark Mark) string {
	s.mu.Lock()
	from := 0
	if !s.e.IsAltScreen() {
		from = max(0, int(mark)-s.e.Pushed())
	}
	rows := s.rowsOf(s.e.CellAt)
	s.mu.Unlock()
	lines := []string{}
	for _, r := range rows[min(from, len(rows)):] {
		lines = append(lines, Text(r))
	}
	return strings.Join(lines, "\n")
}
