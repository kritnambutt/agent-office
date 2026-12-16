package gogen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Schema is the part of JSON Schema that ts-json-schema-generator writes for the protocol.
type Schema struct {
	Ref                  string          `json:"$ref"`
	Type                 json.RawMessage `json:"type"` // a name, or a list of them
	Enum                 []any           `json:"enum"`
	Const                json.RawMessage `json:"const"`
	AnyOf                []*Schema       `json:"anyOf"`
	Items                json.RawMessage `json:"items"` // a schema, or a list of them for a tuple
	MinItems             *int            `json:"minItems"`
	MaxItems             *int            `json:"maxItems"`
	AdditionalProperties json.RawMessage `json:"additionalProperties"`
	Properties           Ordered         `json:"properties"`
	Required             []string        `json:"required"`
	Description          string          `json:"description"`
}

// Ordered is a JSON object that remembers the order of its keys, so the Go fields come out in the
// order the TypeScript declares them.
type Ordered struct {
	Keys   []string
	Values map[string]*Schema
}

// UnmarshalJSON reads the object a key at a time.
func (o *Ordered) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return fmt.Errorf("properties: not an object")
	}
	o.Values = map[string]*Schema{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		k := tok.(string)
		var s Schema
		if err := dec.Decode(&s); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		o.Keys = append(o.Keys, k)
		o.Values[k] = &s
	}
	return nil
}

// types is the schema's type names: none, one, or several.
func (s *Schema) types() []string {
	if len(s.Type) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(s.Type, &one) == nil {
		return []string{one}
	}
	var many []string
	json.Unmarshal(s.Type, &many)
	return many
}

func (s *Schema) is(t string) bool {
	ts := s.types()
	return len(ts) == 1 && ts[0] == t
}

// constString is the schema's const when it's a string.
func (s *Schema) constString() (string, bool) {
	var c string
	if len(s.Const) == 0 || json.Unmarshal(s.Const, &c) != nil {
		return "", false
	}
	return c, true
}

// tuple is the item schemas of a fixed-length array, or nil when it isn't one.
func (s *Schema) tuple() []*Schema {
	if len(s.Items) == 0 || s.Items[0] != '[' {
		return nil
	}
	var items []*Schema
	json.Unmarshal(s.Items, &items)
	return items
}

// items is the schema of a list's items, or nil.
func (s *Schema) items() *Schema {
	if len(s.Items) == 0 || s.Items[0] != '{' {
		return nil
	}
	var it Schema
	json.Unmarshal(s.Items, &it)
	return &it
}

// additional is the schema of a record's values, or nil when it has none.
func (s *Schema) additional() *Schema {
	if len(s.AdditionalProperties) == 0 || s.AdditionalProperties[0] != '{' {
		return nil
	}
	var v Schema
	json.Unmarshal(s.AdditionalProperties, &v)
	return &v
}

func (s *Schema) required(k string) bool {
	for _, r := range s.Required {
		if r == k {
			return true
		}
	}
	return false
}

var wordRe = regexp.MustCompile(`(^|[^A-Za-z0-9]+)([A-Za-z0-9])`)

// Pascal is a TypeScript name or message type as a Go identifier: "floor.enter" → "FloorEnter".
func Pascal(s string) string {
	return wordRe.ReplaceAllStringFunc(s, func(m string) string {
		return strings.ToUpper(m[len(m)-1:])
	})
}

var saneRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

func sane(n string) bool { return saneRe.MatchString(n) }
