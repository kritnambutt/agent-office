package main

import (
	"fmt"
	"strings"
)

// Snap holds what a snapshot is made from, whichever emulator it came from.
type Snap struct {
	Cols, Rows int
	Scrollback [][]Cell // oldest first
	Main       [][]Cell // the main screen
	Alt        [][]Cell // nil unless the alternate screen is showing
	Cursor     [2]int
	Modes      []int // DECSET modes to switch back on (mouse, bracketed paste, ...)
	CursorHide bool
}

func sgrColor(c string, fg bool) string {
	base := 30
	if !fg {
		base = 40
	}
	switch {
	case c == "d" || c == "":
		return fmt.Sprint(base + 9)
	case strings.HasPrefix(c, "p:"):
		var n int
		fmt.Sscanf(c, "p:%d", &n)
		if n < 8 {
			return fmt.Sprint(base + n)
		}
		if n < 16 {
			return fmt.Sprint(base + 60 + n - 8)
		}
		return fmt.Sprintf("%d;5;%d", base+8, n)
	case strings.HasPrefix(c, "rgb:"):
		var r, g, b int
		fmt.Sscanf(c[4:], "%02x%02x%02x", &r, &g, &b)
		return fmt.Sprintf("%d;2;%d;%d;%d", base+8, r, g, b)
	}
	return fmt.Sprint(base + 9)
}

var flagSgr = map[rune]string{'b': "1", 'd': "2", 'i': "3", 'u': "4", 'r': "7", 'h': "8", 's': "9"}

func sgr(c Cell) string {
	parts := []string{"0"}
	for _, f := range c.Flags {
		parts = append(parts, flagSgr[f])
	}
	if c.Fg != "d" && c.Fg != "" {
		parts = append(parts, sgrColor(c.Fg, true))
	}
	if c.Bg != "d" && c.Bg != "" {
		parts = append(parts, sgrColor(c.Bg, false))
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

func blank(c Cell) bool {
	return (c.Ch == "" || c.Ch == " ") && (c.Bg == "d" || c.Bg == "") && !strings.ContainsAny(c.Flags, "ru")
}

func writeRow(b *strings.Builder, row []Cell, cur *string) {
	link := ""
	defer func() {
		if link != "" {
			b.WriteString("\x1b]8;;\x1b\\")
		}
	}()
	end := len(row)
	for end > 0 && blank(row[end-1]) {
		end--
	}
	for x := 0; x < end; x++ {
		c := row[x]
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
}

func writeRows(b *strings.Builder, rows [][]Cell) {
	cur := "\x1b[0m"
	for i, r := range rows {
		if i > 0 {
			b.WriteString("\x1b[0m\r\n")
			cur = "\x1b[0m"
		}
		writeRow(b, r, &cur)
	}
	b.WriteString("\x1b[0m")
}

// Serialize writes s the way xterm.js's serialize addon does: scrollback and the main screen as
// lines, then the alternate screen if one is up, then the cursor and the modes.
func Serialize(s Snap) string {
	var b strings.Builder
	main := append(append([][]Cell{}, s.Scrollback...), s.Main...)
	// Trailing empty rows of the main screen need not be written, but the cursor row must exist.
	keep := len(s.Scrollback) + s.Cursor[1] + 1
	if s.Alt != nil || len(s.Scrollback) > 0 {
		keep = len(s.Scrollback) + s.Rows
	}
	for len(main) > keep {
		last := main[len(main)-1]
		empty := true
		for _, c := range last {
			if !blank(c) {
				empty = false
				break
			}
		}
		if !empty {
			break
		}
		main = main[:len(main)-1]
	}
	writeRows(&b, main)
	if s.Alt != nil {
		b.WriteString("\x1b[?1049h\x1b[H")
		writeRows(&b, s.Alt)
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", s.Cursor[1]+1, s.Cursor[0]+1)
	for _, m := range s.Modes {
		fmt.Fprintf(&b, "\x1b[?%dh", m)
	}
	if s.CursorHide {
		b.WriteString("\x1b[?25l")
	}
	return b.String()
}
