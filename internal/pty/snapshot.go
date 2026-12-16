package pty

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Snapshot is what a fresh xterm.js replays to show the same scrollback, screen, cursor and
// modes, the way src/server/screen.ts makes one with xterm.js's serialize addon: scrollback and
// the main screen as lines, then the alternate screen if one is up, then the cursor and modes.
// OSC 8 links and the scroll region are kept, which the serialize addon drops.
func (s *Screen) Snapshot() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.e.CursorPosition()
	scroll := s.scrollback()
	var main, alt [][]Cell
	if s.e.IsAltScreen() {
		main = s.rowsOf(s.e.MainCellAt)
		alt = s.rowsOf(s.e.CellAt)
	} else {
		main = s.rowsOf(s.e.CellAt)
	}
	var b strings.Builder
	lines := append(scroll, main...)
	// Trailing empty rows of the main screen need not be written, but the cursor's row must be.
	keep := len(scroll) + p.Y + 1
	if alt != nil || len(scroll) > 0 {
		keep = len(scroll) + s.rows
	}
	for len(lines) > keep && emptyRow(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	writeRows(&b, lines)
	if alt != nil {
		b.WriteString("\x1b[?1049h\x1b[H")
		writeRows(&b, alt)
	}
	// The scroll region, before the cursor: setting one homes it.
	if top, bottom := s.e.VerticalMargins(); top > 0 || bottom < s.rows {
		fmt.Fprintf(&b, "\x1b[%d;%dr", top+1, bottom)
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", p.Y+1, p.X+1)
	s.writeModes(&b)
	if s.e.CursorHidden() {
		b.WriteString("\x1b[?25l")
	}
	return b.String()
}

// The modes xterm.js's serialize addon puts back, plus the mouse report encoding that
// src/server/screen.ts adds (without it a browser sends OpenCode's wheel in the wrong encoding).
var snapModes = []struct {
	m  ansi.Mode
	on string
}{
	{ansi.ModeCursorKeys, "\x1b[?1h"},
	{ansi.ModeNumericKeypad, "\x1b[?66h"},
	{ansi.ModeBracketedPaste, "\x1b[?2004h"},
	{ansi.ModeInsertReplace, "\x1b[4h"},
	{ansi.ModeOrigin, "\x1b[?6h"},
	{ansi.ModeFocusEvent, "\x1b[?1004h"},
}

// Mouse tracking is one mode in xterm.js: the widest one set wins.
var mouseModes = []struct {
	m  ansi.Mode
	on string
}{
	{ansi.ModeMouseAnyEvent, "\x1b[?1003h"},
	{ansi.ModeMouseButtonEvent, "\x1b[?1002h"},
	{ansi.ModeMouseNormal, "\x1b[?1000h"},
	{ansi.ModeMouseX10, "\x1b[?9h"},
}

var mouseEncodings = []struct {
	m  ansi.Mode
	on string
}{
	{ansi.ModeMouseExtSgrPixel, "\x1b[?1016h"},
	{ansi.ModeMouseExtSgr, "\x1b[?1006h"},
}

func (s *Screen) writeModes(b *strings.Builder) {
	for _, m := range snapModes {
		if s.e.ModeSet(m.m) {
			b.WriteString(m.on)
		}
	}
	if !s.e.ModeSet(ansi.ModeAutoWrap) {
		b.WriteString("\x1b[?7l")
	}
	for _, m := range mouseModes {
		if s.e.ModeSet(m.m) {
			b.WriteString(m.on)
			break
		}
	}
	for _, m := range mouseEncodings {
		if s.e.ModeSet(m.m) {
			b.WriteString(m.on)
			break
		}
	}
}

func sgrColor(b *strings.Builder, c string, fg bool) {
	base := 30
	if !fg {
		base = 40
	}
	switch {
	case strings.HasPrefix(c, "p:"):
		n, _ := strconv.Atoi(c[2:])
		switch {
		case n < 8:
			fmt.Fprintf(b, ";%d", base+n)
		case n < 16:
			fmt.Fprintf(b, ";%d", base+60+n-8)
		default:
			fmt.Fprintf(b, ";%d;5;%d", base+8, n)
		}
	case strings.HasPrefix(c, "rgb:") && len(c) == 10:
		v, _ := strconv.ParseUint(c[4:], 16, 32)
		fmt.Fprintf(b, ";%d;2;%d;%d;%d", base+8, v>>16, v>>8&0xff, v&0xff)
	}
}

var flagSgr = map[rune]string{'b': ";1", 'd': ";2", 'i': ";3", 'u': ";4", 'r': ";7", 'h': ";8", 's': ";9"}

func sgr(c Cell) string {
	var b strings.Builder
	b.WriteString("\x1b[0")
	for _, f := range c.Flags {
		b.WriteString(flagSgr[f])
	}
	if c.Fg != "d" && c.Fg != "" {
		sgrColor(&b, c.Fg, true)
	}
	if c.Bg != "d" && c.Bg != "" {
		sgrColor(&b, c.Bg, false)
	}
	b.WriteByte('m')
	return b.String()
}

func blank(c Cell) bool {
	return (c.Ch == "" || c.Ch == " ") && (c.Bg == "d" || c.Bg == "") && !strings.ContainsAny(c.Flags, "ru")
}

func emptyRow(row []Cell) bool {
	for _, c := range row {
		if !blank(c) {
			return false
		}
	}
	return true
}

func writeRow(b *strings.Builder, row []Cell, cur *string) {
	link := ""
	end := len(row)
	for end > 0 && blank(row[end-1]) {
		end--
	}
	for _, c := range row[:end] {
		if c.W == 0 && c.Ch == "" {
			continue // the right half of a wide character
		}
		if c.Link != link {
			fmt.Fprintf(b, "\x1b]8;;%s\x1b\\", c.Link)
			link = c.Link
		}
		if s := sgr(c); s != *cur {
			b.WriteString(s)
			*cur = s
		}
		if c.Ch == "" {
			b.WriteByte(' ')
		} else {
			b.WriteString(c.Ch)
		}
	}
	if link != "" {
		b.WriteString("\x1b]8;;\x1b\\")
	}
}

func writeRows(b *strings.Builder, rows [][]Cell) {
	const reset = "\x1b[0m"
	cur := reset
	for i, r := range rows {
		if i > 0 {
			b.WriteString(reset + "\r\n")
			cur = reset
		}
		writeRow(b, r, &cur)
	}
	b.WriteString(reset)
}
