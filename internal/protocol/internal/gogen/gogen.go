// Package gogen writes the Go types of the office's WebSocket protocol from its JSON Schema
// (internal/protocol/schema.json, made from src/shared/protocol.ts by scripts/gen-go-protocol.ts).
//
// TypeScript shapes map to Go like this:
//   - an object type is a struct; an optional field is a pointer (or a slice, map or RawMessage)
//     tagged omitzero, so a field that's absent stays absent and one that's empty stays empty;
//   - a union of string literals (or of named ones) is a string, with constants when it's named;
//   - a union of objects told apart by one string field ({ do: 'pack' } | { do: 'say'; text }...) is
//     one struct with every field of every member;
//   - string | string[] is StringOrList; a tuple ([text, fg, bg, flags]) is a struct that's an array
//     on the wire;
//   - number is float64, as JSON has no integers; anything else left is a json.RawMessage.
package gogen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"net/url"
	"sort"
	"strings"
)

type gen struct {
	defs    map[string]*Schema
	out     []string
	emitted map[string]bool
	// Raw lists where a shape was left as json.RawMessage.
	Raw []string
}

// Message is one message type of one side.
type Message struct {
	Side string // "Client" or "Server"
	T    string
	Name string // its Go type
	S    *Schema
}

func load(schema []byte) (map[string]*Schema, error) {
	var doc struct {
		Definitions map[string]*Schema `json:"definitions"`
	}
	if err := json.Unmarshal(schema, &doc); err != nil {
		return nil, err
	}
	return doc.Definitions, nil
}

func defOf(ref string) string {
	n := ref[strings.LastIndexByte(ref, '/')+1:]
	if d, err := url.PathUnescape(n); err == nil {
		return d
	}
	return n
}

func (g *gen) get(s *Schema) *Schema {
	for s.Ref != "" {
		s = g.defs[defOf(s.Ref)]
	}
	return s
}

// Messages is every message type, the browser's (ClientMsg) then the server's (ServerMsg), in the
// order the TypeScript unions list them.
func messages(defs map[string]*Schema) ([]Message, error) {
	g := &gen{defs: defs}
	var flat func(s *Schema) []*Schema
	flat = func(s *Schema) []*Schema {
		r := g.get(s)
		if r.AnyOf == nil {
			return []*Schema{r}
		}
		var out []*Schema
		for _, x := range r.AnyOf {
			out = append(out, flat(x)...)
		}
		return out
	}
	var msgs []Message
	seen := map[string]map[string]bool{"Client": {}, "Server": {}}
	for _, side := range []string{"Client", "Server"} {
		root, ok := defs[side+"Msg"]
		if !ok {
			return nil, fmt.Errorf("no %sMsg in the schema", side)
		}
		for _, m := range flat(root) {
			tp := m.Properties.Values["t"]
			if tp == nil {
				return nil, fmt.Errorf("a %sMsg without a t", side)
			}
			t, ok := tp.constString()
			if !ok {
				return nil, fmt.Errorf("a %sMsg without a string t", side)
			}
			seen[side][t] = true
			msgs = append(msgs, Message{Side: side, T: t, S: m})
		}
	}
	for i := range msgs {
		prefix := ""
		if seen["Client"][msgs[i].T] && seen["Server"][msgs[i].T] {
			prefix = msgs[i].Side
		}
		msgs[i].Name = prefix + Pascal(msgs[i].T) + "Msg"
	}
	return msgs, nil
}

func comment(s *Schema, indent string) string {
	if s == nil || s.Description == "" {
		return ""
	}
	var b strings.Builder
	for _, l := range strings.Split(s.Description, "\n") {
		b.WriteString(indent + "// " + l + "\n")
	}
	return b.String()
}

// stringEnum is the values of a string union (literals, or named unions of them), or nil.
func (g *gen) stringEnum(s *Schema) []string {
	s = g.get(s)
	if c, ok := s.constString(); ok {
		return []string{c}
	}
	if len(s.Enum) > 0 {
		var out []string
		for _, v := range s.Enum {
			str, ok := v.(string)
			if !ok {
				return nil
			}
			out = append(out, str)
		}
		return out
	}
	if len(s.AnyOf) > 0 {
		var out []string
		for _, x := range s.AnyOf {
			vs := g.stringEnum(x)
			if vs == nil {
				return nil
			}
			out = append(out, vs...)
		}
		return out
	}
	return nil
}

// withoutNull is s without null in it, when null is one of its options.
func withoutNull(s *Schema) *Schema {
	if ts := s.types(); len(ts) > 1 {
		var rest []string
		for _, t := range ts {
			if t != "null" {
				rest = append(rest, t)
			}
		}
		if len(rest) < len(ts) {
			c := *s
			if len(rest) == 1 {
				c.Type, _ = json.Marshal(rest[0])
			} else {
				c.Type, _ = json.Marshal(rest)
			}
			return &c
		}
	}
	if len(s.AnyOf) > 0 {
		var rest []*Schema
		for _, x := range s.AnyOf {
			if !x.is("null") {
				rest = append(rest, x)
			}
		}
		if len(rest) < len(s.AnyOf) {
			if len(rest) == 1 {
				return rest[0]
			}
			c := *s
			c.AnyOf = rest
			return &c
		}
	}
	return nil
}

func reference(t string) bool {
	return strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") || strings.HasPrefix(t, "*") || t == "json.RawMessage" || t == "any"
}

// tagged is the field that tells a union's object members apart ("do" in SendHomeStep), or "".
func (g *gen) tagged(s *Schema) string {
	if len(s.AnyOf) < 2 {
		return ""
	}
	var members []*Schema
	for _, x := range s.AnyOf {
		m := g.get(x)
		if !m.is("object") || m.Properties.Values == nil {
			return ""
		}
		members = append(members, m)
	}
	for _, k := range members[0].Properties.Keys {
		seen := map[string]bool{}
		ok := true
		for _, m := range members {
			p := m.Properties.Values[k]
			c, isConst := "", false
			if p != nil {
				c, isConst = p.constString()
			}
			if !isConst || !m.required(k) || seen[c] {
				ok = false
				break
			}
			seen[c] = true
		}
		if ok {
			return k
		}
	}
	return ""
}

// merged is a tagged union as one object with every member's fields: required where every member
// requires it, and a plain string where the members differ only in which strings they take.
func (g *gen) merged(s *Schema, tag string) *Schema {
	out := &Schema{Type: json.RawMessage(`"object"`), Description: s.Description, Properties: Ordered{Values: map[string]*Schema{}}}
	var members []*Schema
	var tags []string
	for _, x := range s.AnyOf {
		m := g.get(x)
		members = append(members, m)
		c, _ := m.Properties.Values[tag].constString()
		tags = append(tags, c)
	}
	if out.Description != "" {
		out.Description += "\n"
	}
	out.Description += fmt.Sprintf("One of %s, by %s.", strings.Join(tags, ", "), tag)
	for _, m := range members {
		for _, k := range m.Properties.Keys {
			if _, done := out.Properties.Values[k]; done {
				continue
			}
			var all []*Schema
			everywhere := true
			for _, o := range members {
				if p, ok := o.Properties.Values[k]; ok {
					all = append(all, p)
					everywhere = everywhere && o.required(k)
				} else {
					everywhere = false
				}
			}
			p := all[0]
			strs := true
			for _, q := range all {
				strs = strs && g.stringEnum(q) != nil
			}
			if strs && len(all) > 1 {
				p = &Schema{Type: json.RawMessage(`"string"`), Description: all[0].Description}
			} else {
				a, _ := json.Marshal(all[0])
				for _, q := range all[1:] {
					if b, _ := json.Marshal(q); !bytes.Equal(a, b) {
						p = &Schema{Description: all[0].Description, AnyOf: all} // left as json.RawMessage
					}
				}
			}
			out.Properties.Keys = append(out.Properties.Keys, k)
			out.Properties.Values[k] = p
			if everywhere {
				out.Required = append(out.Required, k)
			}
		}
	}
	return out
}

// stringOrList says whether s is string | string[].
func (g *gen) stringOrList(s *Schema) bool {
	if len(s.AnyOf) != 2 {
		return false
	}
	a, b := g.get(s.AnyOf[0]), g.get(s.AnyOf[1])
	if !a.is("string") {
		a, b = b, a
	}
	it := b.items()
	return a.is("string") && b.is("array") && it != nil && g.get(it).is("string")
}

// nameOrObject splits a union of string literals and one object type (SendHomePlace: 'door' |
// 'stairs' | { x; z }) into the names and the object, or says it isn't one.
func (g *gen) nameOrObject(s *Schema) ([]string, *Schema, bool) {
	var names []string
	var obj *Schema
	for _, x := range s.AnyOf {
		if e := g.stringEnum(x); e != nil {
			names = append(names, e...)
			continue
		}
		m := g.get(x)
		if obj != nil || !m.is("object") || m.Properties.Values == nil {
			return nil, nil, false
		}
		obj = m
	}
	return names, obj, obj != nil && len(names) > 0
}

// goType is the Go type for s; hint names a struct that has to be made for it.
func (g *gen) goType(s *Schema, hint, where string) string {
	if s.Ref != "" {
		n := defOf(s.Ref)
		if sane(n) {
			g.named(n, g.defs[n])
			return n
		}
		return g.goType(g.defs[n], hint, where)
	}
	if nn := withoutNull(s); nn != nil {
		t := g.goType(nn, hint, where)
		if reference(t) {
			return t
		}
		return "*" + t
	}
	if g.stringEnum(s) != nil {
		return "string"
	}
	if len(s.AnyOf) > 0 {
		if g.stringOrList(s) {
			return "StringOrList"
		}
		if tag := g.tagged(s); tag != "" {
			g.named(hint, g.merged(s, tag))
			return hint
		}
		if _, _, ok := g.nameOrObject(s); ok {
			g.named(hint, s)
			return hint
		}
		g.Raw = append(g.Raw, where)
		return "json.RawMessage"
	}
	if len(s.types()) > 1 {
		g.Raw = append(g.Raw, where)
		return "json.RawMessage"
	}
	switch {
	case s.is("string"):
		return "string"
	case s.is("number"):
		return "float64"
	case s.is("integer"):
		return "int64"
	case s.is("boolean"):
		return "bool"
	case s.is("null"):
		return "any"
	case s.is("array"):
		if s.tuple() != nil {
			g.named(hint, s)
			return hint
		}
		if it := s.items(); it != nil {
			return "[]" + g.goType(it, hint+"Item", where+"[]")
		}
		return "[]any"
	case s.is("object"):
		if s.Properties.Values != nil {
			g.named(hint, s)
			return hint
		}
		if v := s.additional(); v != nil {
			return "map[string]" + g.goType(v, hint+"Value", where+"{}")
		}
		return "map[string]any"
	}
	return "any"
}

func (g *gen) field(name string, s *Schema, required bool, owner string) string {
	t := g.goType(s, owner+Pascal(name), owner+"."+name)
	if !required && !reference(t) {
		t = "*" + t // absent and zero are different on the wire
	}
	tag := name
	if !required {
		// omitzero, not omitempty: an empty list the server sends stays [] instead of vanishing.
		tag += ",omitzero"
	}
	id := Pascal(name)
	if id == "" {
		id = "X"
	}
	return fmt.Sprintf("%s\t%s %s `json:%q`", comment(s, "\t"), id, t, tag)
}

func (g *gen) named(name string, s *Schema) {
	if g.emitted[name] {
		return
	}
	g.emitted[name] = true
	if vals := g.stringEnum(s); vals != nil && s.Properties.Values == nil {
		seen := map[string]bool{}
		var lines []string
		for i, v := range vals {
			id := Pascal(v)
			if id == "" || !sane(id) || seen[id] {
				id = fmt.Sprintf("Value%d", i)
			}
			seen[id] = true
			lines = append(lines, fmt.Sprintf("\t%s%s %s = %q", name, id, name, v))
		}
		g.out = append(g.out, fmt.Sprintf("%stype %s string\n\nconst (\n%s\n)\n", comment(s, ""), name, strings.Join(lines, "\n")))
		return
	}
	if items := s.tuple(); items != nil {
		var fields, enc, dec []string
		for i, it := range items {
			t := g.goType(it, fmt.Sprintf("%sV%d", name, i), fmt.Sprintf("%s[%d]", name, i))
			fields = append(fields, fmt.Sprintf("%s\tV%d %s", comment(it, "\t"), i, t))
			enc = append(enc, fmt.Sprintf("t.V%d", i))
			dec = append(dec, fmt.Sprintf("&t.V%d", i))
		}
		g.out = append(g.out, fmt.Sprintf(`%s// On the wire it's an array of %d.
type %s struct {
%s
}

// MarshalJSON writes it as an array.
func (t %s) MarshalJSON() ([]byte, error) { return marshalTuple(%s) }

// UnmarshalJSON reads it from an array.
func (t *%s) UnmarshalJSON(b []byte) error { return unmarshalTuple(b, %s) }
`, comment(s, ""), len(items), name, strings.Join(fields, "\n"), name, strings.Join(enc, ", "), name, strings.Join(dec, ", ")))
		return
	}
	if s.Properties.Values != nil {
		var body []string
		for _, k := range s.Properties.Keys {
			body = append(body, g.field(k, s.Properties.Values[k], s.required(k), name))
		}
		g.out = append(g.out, fmt.Sprintf("%stype %s struct {\n%s\n}\n", comment(s, ""), name, strings.Join(body, "\n")))
		return
	}
	if tag := g.tagged(s); tag != "" {
		g.emitted[name] = false
		g.named(name, g.merged(s, tag))
		return
	}
	if names, obj, ok := g.nameOrObject(s); ok {
		quoted := make([]string, len(names))
		for i, n := range names {
			quoted[i] = fmt.Sprintf("%q", n)
		}
		g.named(name+"Object", obj)
		g.out = append(g.out, fmt.Sprintf(`%s// On the wire it's either a string or an object.
type %s struct {
	// Name is one of %s, when it's a name.
	Name string
	// Object is set when it's an object instead.
	Object *%sObject
}

// MarshalJSON writes the name, or the object.
func (v %s) MarshalJSON() ([]byte, error) { return marshalNameOr(v.Name, v.Object) }

// UnmarshalJSON reads a name or an object.
func (v *%s) UnmarshalJSON(b []byte) error { return unmarshalNameOr(b, &v.Name, &v.Object) }
`, comment(s, ""), name, strings.Join(quoted, ", "), name, name, name))
		return
	}
	g.out = append(g.out, fmt.Sprintf("%stype %s = %s\n", comment(s, ""), name, g.goType(s, name+"Value", name)))
}

// Generate is the Go source of package protocol for this schema, gofmt'd, and where it had to
// leave a shape as json.RawMessage.
func Generate(schema []byte) ([]byte, []string, error) {
	defs, err := load(schema)
	if err != nil {
		return nil, nil, err
	}
	msgs, err := messages(defs)
	if err != nil {
		return nil, nil, err
	}
	g := &gen{defs: defs, emitted: map[string]bool{}}
	for _, m := range msgs {
		g.named(m.Name, m.S)
	}
	var reg strings.Builder
	for _, side := range []string{"Client", "Server"} {
		who := "a browser sends"
		if side == "Server" {
			who = "the office sends"
		}
		fmt.Fprintf(&reg, "// %sMsgs makes the Go value of each message %s, by its t.\nvar %sMsgs = map[string]func() any{\n", side, who, side)
		for _, m := range msgs {
			if m.Side == side {
				fmt.Fprintf(&reg, "\t%q: func() any { return new(%s) },\n", m.T, m.Name)
			}
		}
		reg.WriteString("}\n\n")
	}
	src := fmt.Sprintf(`// Code generated by internal/protocol/internal/gen from schema.json. DO NOT EDIT.

package protocol

import "encoding/json"

var _ json.RawMessage

%s
%s`, strings.Join(g.out, "\n"), reg.String())
	out, err := format.Source([]byte(src))
	if err != nil {
		return nil, nil, fmt.Errorf("gofmt: %w", err)
	}
	raw := append([]string(nil), g.Raw...)
	sort.Strings(raw)
	return out, raw, nil
}
