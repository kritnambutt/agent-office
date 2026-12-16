package main

import (
	"fmt"
	"image/color"
	"regexp"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	charmvt "github.com/charmbracelet/x/vt"
	forkvt "github.com/unixshells/vt-go"
)

// charmLike is what github.com/charmbracelet/x/vt and its fork github.com/unixshells/vt-go share.
type charmLike interface {
	Write([]byte) (int, error)
	Read([]byte) (int, error)
	CellAt(x, y int) *uv.Cell
	CursorPosition() uv.Position
	IsAltScreen() bool
	ScrollbackLen() int
	ScrollbackCellAt(x, y int) *uv.Cell
}

type charmEmu struct {
	e          charmLike
	cols, rows int
	title      string
	modes      map[int]bool
	hidden     bool
	main       [][]Cell // the main screen as it was when the alternate one came up
}

// The emulators keep no public copy of the main screen while the alternate one is up, so the
// adapter takes one just before a program switches.
var altOn = regexp.MustCompile(`\x1b\[\?(1049|1047|47)h`)

func (c *charmEmu) Write(p []byte) {
	for len(p) > 0 {
		loc := altOn.FindIndex(p)
		if loc == nil || c.e.IsAltScreen() {
			c.e.Write(p)
			return
		}
		c.e.Write(p[:loc[0]])
		c.main = c.rowsOf(c.e.CellAt)
		c.e.Write(p[loc[0]:loc[1]])
		p = p[loc[1]:]
	}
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

func uvCell(c *uv.Cell) Cell {
	if c == nil {
		return Cell{Ch: "", W: 1, Fg: "d", Bg: "d"}
	}
	f := ""
	a := c.Style.Attrs
	if a&uv.AttrBold != 0 {
		f += "b"
	}
	if a&uv.AttrFaint != 0 {
		f += "d"
	}
	if a&uv.AttrItalic != 0 {
		f += "i"
	}
	if c.Style.Underline != uv.UnderlineNone || c.Link.URL != "" {
		f += "u"
	}
	if a&uv.AttrReverse != 0 {
		f += "r"
	}
	if a&uv.AttrStrikethrough != 0 {
		f += "s"
	}
	if a&uv.AttrConceal != 0 {
		f += "h"
	}
	ch := c.Content
	if ch == " " {
		ch = ""
	}
	return Cell{Ch: ch, W: c.Width, Fg: colorName(c.Style.Fg), Bg: colorName(c.Style.Bg), Flags: f, Link: c.Link.URL}
}

func (c *charmEmu) rowsOf(at func(x, y int) *uv.Cell) [][]Cell {
	rows := make([][]Cell, c.rows)
	for y := range rows {
		rows[y] = make([]Cell, c.cols)
		for x := 0; x < c.cols; x++ {
			rows[y][x] = uvCell(at(x, y))
		}
	}
	return rows
}

func (c *charmEmu) scrollback() [][]Cell {
	n := c.e.ScrollbackLen()
	out := make([][]Cell, n)
	for y := 0; y < n; y++ {
		out[y] = make([]Cell, c.cols)
		for x := 0; x < c.cols; x++ {
			out[y][x] = uvCell(c.e.ScrollbackCellAt(x, y))
		}
	}
	return out
}

func text(row []Cell) string {
	s := ""
	for _, c := range row {
		if c.W == 0 && c.Ch == "" {
			continue
		}
		if c.Ch == "" {
			s += " "
		} else {
			s += c.Ch
		}
	}
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}

func (c *charmEmu) Grid() Grid {
	p := c.e.CursorPosition()
	g := Grid{Cols: c.cols, Rows: c.rows, Alt: c.e.IsAltScreen(), Cursor: [2]int{p.X, p.Y}, Title: c.title, Screen: c.rowsOf(c.e.CellAt)}
	for _, r := range c.scrollback() {
		g.Scrollback = append(g.Scrollback, text(r))
	}
	return g
}

var snapModes = []int{1, 1000, 1002, 1003, 1004, 1006, 1016, 2004}

func (c *charmEmu) Snapshot() string {
	p := c.e.CursorPosition()
	s := Snap{Cols: c.cols, Rows: c.rows, Scrollback: c.scrollback(), Cursor: [2]int{p.X, p.Y}, CursorHide: c.hidden}
	if c.e.IsAltScreen() {
		s.Main = c.main
		s.Alt = c.rowsOf(c.e.CellAt)
	} else {
		s.Main = c.rowsOf(c.e.CellAt)
	}
	for _, m := range snapModes {
		if c.modes[m] {
			s.Modes = append(s.Modes, m)
		}
	}
	return Serialize(s)
}

func drain(e charmLike) {
	// Replies to queries (DA, XTVERSION, ...) go to the emulator's input pipe; nothing reads them here,
	// but a full pipe would block Write.
	buf := make([]byte, 4096)
	for {
		if _, err := e.Read(buf); err != nil {
			return
		}
	}
}

func modeNum(m ansi.Mode) (int, bool) {
	if d, ok := m.(ansi.DECMode); ok {
		return int(d), true
	}
	return 0, false
}

func init() {
	emulators["charm"] = func(cols, rows int) Emu {
		e := charmvt.NewEmulator(cols, rows)
		e.SetScrollbackSize(3000)
		c := &charmEmu{e: e, cols: cols, rows: rows, modes: map[int]bool{}}
		e.SetCallbacks(charmvt.Callbacks{
			Title:            func(s string) { c.title = s },
			CursorVisibility: func(v bool) { c.hidden = !v },
			EnableMode: func(m ansi.Mode) {
				if n, ok := modeNum(m); ok {
					c.modes[n] = true
				}
			},
			DisableMode: func(m ansi.Mode) {
				if n, ok := modeNum(m); ok {
					c.modes[n] = false
				}
			},
		})
		go drain(e)
		return c
	}
	emulators["unixshells"] = func(cols, rows int) Emu {
		e := forkvt.NewEmulator(cols, rows)
		e.SetScrollbackSize(3000)
		c := &charmEmu{e: e, cols: cols, rows: rows, modes: map[int]bool{}}
		e.SetCallbacks(forkvt.Callbacks{
			Title:            func(s string) { c.title = s },
			CursorVisibility: func(v bool) { c.hidden = !v },
			EnableMode: func(m ansi.Mode) {
				if n, ok := modeNum(m); ok {
					c.modes[n] = true
				}
			},
			DisableMode: func(m ansi.Mode) {
				if n, ok := modeNum(m); ok {
					c.modes[n] = false
				}
			},
		})
		go drain(e)
		return c
	}
}
