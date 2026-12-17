// Package search is how the 🔎 search compares text (src/shared/search.ts): any case, and a run of
// whitespace (a TUI's padding) as one space. The browser finds a hit again in its own copy of a
// terminal by the same rules.
package search

import (
	"strings"
	"unicode/utf16"
)

const (
	// Min: queries shorter than this match too much to be useful.
	Min = 2
	Max = 200
)

// Key is text as a search compares it.
func Key(text string) string { return strings.ToLower(strings.Join(strings.Fields(text), " ")) }

// Snippet is text with its whitespace collapsed, cut down to about width characters around the match.
func Snippet(text, needle string, width int) string {
	flat := utf16.Encode([]rune(strings.Join(strings.Fields(text), " ")))
	if len(flat) <= width {
		return string(utf16.Decode(flat))
	}
	lower := utf16.Encode([]rune(strings.ToLower(string(utf16.Decode(flat)))))
	at := indexUnits(lower, utf16.Encode([]rune(needle)))
	n := len(utf16.Encode([]rune(needle)))
	start := max(0, min(at-(width-n)/3, len(flat)-width))
	end := start + width
	out := strings.TrimSpace(string(utf16.Decode(flat[start:end])))
	if start > 0 {
		out = "…" + out
	}
	if end < len(flat) {
		out += "…"
	}
	return out
}

func indexUnits(hay, needle []uint16) int {
	for i := 0; i+len(needle) <= len(hay); i++ {
		ok := true
		for j := range needle {
			if hay[i+j] != needle[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}
