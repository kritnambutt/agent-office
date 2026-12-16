package officeworkers

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
)

// JSON as JavaScript writes it (JSON.stringify), for answers and texts that have to come out as the
// Node command's do: keys in the order they came, its number and string forms, its indenting.

// jsonString is a string as JSON.stringify writes it: no HTML escapes, U+2028 and U+2029 as they are.
func jsonString(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	out := strings.TrimSuffix(b.String(), "\n")
	bs := string(rune(92)) + "u"
	return strings.NewReplacer(bs+"2028", string(rune(0x2028)), bs+"2029", string(rune(0x2029))).Replace(out)
}

// jsNumber is a number as JavaScript writes it.
func jsNumber(f float64) string {
	if f == 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		if f == 0 {
			return "0"
		}
		return "null"
	}
	if a := math.Abs(f); a >= 1e21 || a < 1e-6 {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		mant, exp, _ := strings.Cut(s, "e")
		sign := exp[0]
		exp = strings.TrimLeft(exp[1:], "0")
		return mant + "e" + string(sign) + exp
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// restringify is JSON.stringify(JSON.parse(raw), null, indent): raw again in JavaScript's form,
// keys in the order they came. ok is false when raw isn't JSON.
func restringify(raw []byte, indent string) (string, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var b strings.Builder
	if err := writeValue(d, &b, indent, 0); err != nil {
		return "", false
	}
	if _, err := d.Token(); err != io.EOF {
		return "", false
	}
	return b.String(), true
}

func writeValue(d *json.Decoder, b *strings.Builder, indent string, depth int) error {
	t, err := d.Token()
	if err != nil {
		return err
	}
	return writeToken(d, t, b, indent, depth)
}

func writeToken(d *json.Decoder, t json.Token, b *strings.Builder, indent string, depth int) error {
	newline := func(n int) {
		if indent != "" {
			b.WriteString("\n" + strings.Repeat(indent, n))
		}
	}
	switch v := t.(type) {
	case json.Delim:
		closing := map[json.Delim]string{'{': "}", '[': "]"}[v]
		b.WriteString(string(v))
		// Objects keep the last of a key given twice, where it first came.
		type entry struct {
			key string
			val string
		}
		var entries []entry
		at := map[string]int{}
		for d.More() {
			key := ""
			if v == '{' {
				kt, err := d.Token()
				if err != nil {
					return err
				}
				key, _ = kt.(string)
			}
			var sub strings.Builder
			if err := writeValue(d, &sub, indent, depth+1); err != nil {
				return err
			}
			if i, seen := at[key]; seen && v == '{' {
				entries[i].val = sub.String()
				continue
			}
			at[key] = len(entries)
			entries = append(entries, entry{key, sub.String()})
		}
		if _, err := d.Token(); err != nil {
			return err
		}
		for i, e := range entries {
			if i > 0 {
				b.WriteString(",")
			}
			newline(depth + 1)
			if v == '{' {
				b.WriteString(jsonString(e.key) + ":")
				if indent != "" {
					b.WriteString(" ")
				}
			}
			b.WriteString(e.val)
		}
		if len(entries) > 0 {
			newline(depth)
		}
		b.WriteString(closing)
	case string:
		b.WriteString(jsonString(v))
	case json.Number:
		f, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return err
		}
		b.WriteString(jsNumber(f))
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case nil:
		b.WriteString("null")
	}
	return nil
}

// jsTrim is String.prototype.trim.
func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

// isJSSpace is what trim() takes for white space in JavaScript.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// field is the JSON of an object's key, in JavaScript's form with this indent, or "" when raw
// isn't an object or hasn't the key.
func field(raw, key, indent string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil || m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok {
		return ""
	}
	s, _ := restringify(v, indent)
	return s
}
