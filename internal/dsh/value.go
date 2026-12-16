package dsh

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// What the agent sends is read the way JSON.parse reads it in the Node office: an object keeps its
// keys in order (a tool's first short argument is its summary), numbers are float64, and what
// isn't the type a field needs is as good as missing.

// Obj is a JSON object with its keys in the order they came.
type Obj struct {
	keys []string
	vals map[string]any
}

// Get is o[key].
func (o *Obj) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.vals[key]
	return v, ok
}

// at is o[key], or nil.
func (o *Obj) at(key string) any {
	v, _ := o.Get(key)
	return v
}

// values are o's values in the order Object.values gives them: keys that are array indexes first,
// in ascending order, then the rest as they came.
func (o *Obj) values() []any {
	if o == nil {
		return nil
	}
	var index []string
	var rest []string
	for _, k := range o.keys {
		if arrayIndex(k) {
			index = append(index, k)
		} else {
			rest = append(rest, k)
		}
	}
	slices.SortFunc(index, func(a, b string) int {
		x, _ := strconv.ParseUint(a, 10, 64)
		y, _ := strconv.ParseUint(b, 10, 64)
		return int(x) - int(y)
	})
	out := make([]any, 0, len(o.keys))
	for _, k := range append(index, rest...) {
		out = append(out, o.vals[k])
	}
	return out
}

func arrayIndex(k string) bool {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return false
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < math.MaxUint32
}

// parse reads one JSON value.
func parse(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	v, err := value(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	return v, nil
}

func value(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		switch x {
		case '{':
			o := &Obj{vals: map[string]any{}}
			for d.More() {
				kt, err := d.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := value(d)
				if err != nil {
					return nil, err
				}
				// A repeated key keeps its first place and takes the last value, as JSON.parse does.
				if _, seen := o.vals[k]; !seen {
					o.keys = append(o.keys, k)
				}
				o.vals[k] = v
			}
			_, err := d.Token()
			return o, err
		case '[':
			a := []any{}
			for d.More() {
				v, err := value(d)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			_, err := d.Token()
			return a, err
		}
		return nil, errors.New("unexpected delimiter")
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, err
		}
		return f, nil
	default:
		return x, nil // string, bool, nil
	}
}

func rec(v any) *Obj {
	o, _ := v.(*Obj)
	return o
}

// str is a string that isn't empty, else "".
func str(v any) string {
	s, _ := v.(string)
	return s
}

// num is a finite number.
func num(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && !math.IsInf(f, 0) && !math.IsNaN(f)
}

// JavaScript's strings count UTF-16 units: so do the bounds here.

func units(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// cut is s.slice(0, n), in UTF-16 units.
func cut(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n]))
}

// isSpace is what \s and trim() take for white space in JavaScript.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func trim(s string) string     { return strings.TrimFunc(s, isSpace) }
func trimEnd(s string) string  { return strings.TrimRightFunc(s, isSpace) }
func trimLeft(s string) string { return strings.TrimLeftFunc(s, isSpace) }

// jsSpace is \s in a JavaScript pattern.
const jsSpace = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

// keyList is o's keys, in order.
func (o *Obj) keyList() []string {
	if o == nil {
		return nil
	}
	return o.keys
}
