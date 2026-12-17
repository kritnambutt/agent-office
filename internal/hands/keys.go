package hands

import (
	"fmt"
	"strings"
)

// Modifier flags, as macOS's CGEventFlags has them.
const (
	FlagShift   uint64 = 0x20000
	FlagControl uint64 = 0x40000
	FlagOption  uint64 = 0x80000
	FlagCommand uint64 = 0x100000
)

// Chord is one key press with its modifiers held.
type Chord struct {
	Code  uint16 // macOS virtual key code
	Flags uint64
}

// Virtual key codes for an ANSI keyboard (Carbon's kVK_* values; the same table Opensky's
// app/native.js uses, MIT).
var keyCodes = map[string]uint16{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12,
	"w": 13, "e": 14, "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23,
	"=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33, "i": 34,
	"p": 35, "l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44, "n": 45, "m": 46,
	".": 47, "`": 50,
	"enter": 36, "tab": 48, "space": 49, "backspace": 51, "escape": 53, "delete": 117,
	"home": 115, "end": 119, "pageup": 116, "pagedown": 121,
	"left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100, "f9": 101,
	"f10": 109, "f11": 103, "f12": 111,
}

var modifiers = map[string]uint64{
	"cmd": FlagCommand, "command": FlagCommand, "meta": FlagCommand, "super": FlagCommand,
	"ctrl": FlagControl, "control": FlagControl,
	"alt": FlagOption, "option": FlagOption, "opt": FlagOption,
	"shift": FlagShift,
}

// Names people and models use for the same keys.
var keyAliases = map[string]string{
	"return": "enter", "esc": "escape", "del": "delete", "bs": "backspace", "spacebar": "space",
	"arrowup": "up", "arrowdown": "down", "arrowleft": "left", "arrowright": "right",
	"pgup": "pageup", "pgdn": "pagedown", "forwarddelete": "delete",
}

// ParseChord reads "cmd+shift+t", "Return" or "ctrl-a" into a key and its modifiers.
func ParseChord(s string) (Chord, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return Chord{}, fmt.Errorf("which key?")
	}
	// "+" itself, and "-" as a separator only when it isn't the key.
	var parts []string
	if strings.Contains(s, "+") && s != "+" {
		parts = strings.Split(s, "+")
		if strings.HasSuffix(s, "++") {
			parts = append(parts[:len(parts)-2], "+")
		}
	} else if strings.Contains(s, "-") && len(s) > 1 {
		parts = strings.Split(s, "-")
		if strings.HasSuffix(s, "--") {
			parts = append(parts[:len(parts)-2], "-")
		}
	} else {
		parts = []string{s}
	}
	var c Chord
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if i < len(parts)-1 {
			f, ok := modifiers[p]
			if !ok {
				return Chord{}, fmt.Errorf("%q isn't a modifier (cmd, ctrl, alt, shift)", p)
			}
			c.Flags |= f
			continue
		}
		if a, ok := keyAliases[p]; ok {
			p = a
		}
		if p == "+" {
			p, c.Flags = "=", c.Flags|FlagShift
		}
		code, ok := keyCodes[p]
		if !ok {
			return Chord{}, fmt.Errorf("%q isn't a key I know: use a letter, digit, enter, tab, space, escape, backspace, delete, arrows, home, end, pageup, pagedown or f1-f12", p)
		}
		c.Code = code
	}
	return c, nil
}
