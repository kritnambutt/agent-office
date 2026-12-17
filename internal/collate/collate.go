// Package collate orders strings as JavaScript's localeCompare does, near enough for the names the
// office sorts (paths, tool names), so the Go office lists things in the Node office's order.
package collate

import (
	"strings"
	"unicode"
)

// Compare orders strings roughly as localeCompare does (ICU's root collation): the whole string by
// base letters first (punctuation in ICU's order, then digits, then letters without regard to case
// or accents), then by accents, then lower case before upper.
func Compare(a, b string) int {
	ka, kb := keys(a), keys(b)
	for level := range 3 {
		for i := 0; i < len(ka) && i < len(kb); i++ {
			if d := ka[i][level] - kb[i][level]; d != 0 {
				return d
			}
		}
		if len(ka) != len(kb) {
			return len(ka) - len(kb)
		}
	}
	return 0
}

// punctuation is ICU's order of ASCII punctuation and symbols, which all come before digits.
const punctuation = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

var accents = map[rune]rune{}

func init() {
	for base, all := range map[rune]string{'a': "àáâãäåā", 'c': "çćč", 'e': "èéêëēěę", 'i': "ìíîïī", 'n': "ñń", 'o': "òóôõöøō", 'u': "ùúûüūů", 'y': "ýÿ", 's': "śš", 'z': "źżž"} {
		for _, r := range all {
			accents[r] = base
		}
	}
}

// keys are each character's primary, secondary and tertiary weight.
func keys(s string) [][3]int {
	out := make([][3]int, 0, len(s))
	for _, r := range s {
		lower := unicode.ToLower(r)
		var k [3]int
		if base, ok := accents[lower]; ok {
			lower, k[1] = base, 1
		}
		switch {
		case unicode.IsSpace(r):
			k[0] = int(r)
		case strings.ContainsRune(punctuation, r):
			k[0] = 0x100 + strings.IndexRune(punctuation, r)
		case unicode.IsDigit(r):
			k[0] = 0x200 + int(r)
		case unicode.IsLetter(lower):
			k[0] = 0x1000 + int(lower)
		default:
			k[0] = 0x180 + int(r)%0x80
		}
		if unicode.IsUpper(r) {
			k[2] = 1
		}
		out = append(out, k)
	}
	return out
}
