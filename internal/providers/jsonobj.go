package providers

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

// rawObj is a JSON object read from someone else's file, its keys kept in their order so that
// writing it back changes only what the office changed.
type rawObj struct {
	keys []string
	vals map[string]json.RawMessage
}

func newRawObj() *rawObj { return &rawObj{vals: map[string]json.RawMessage{}} }

// parseRawObj reads a JSON object; anything else is an error.
func parseRawObj(data []byte) (*rawObj, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, errors.New("not an object")
	}
	o := newRawObj()
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		o.set(t.(string), v)
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err == nil {
		return nil, errors.New("trailing data")
	}
	return o, nil
}

func (o *rawObj) has(k string) bool { _, ok := o.vals[k]; return ok }

func (o *rawObj) set(k string, v json.RawMessage) {
	if !o.has(k) {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *rawObj) setValue(k string, v any) {
	o.set(k, json.RawMessage(jsonText(v, "")))
}

func (o *rawObj) del(k string) {
	if !o.has(k) {
		return
	}
	delete(o.vals, k)
	o.keys = slices.DeleteFunc(o.keys, func(s string) bool { return s == k })
}

// obj is the value at k when it's an object.
func (o *rawObj) obj(k string) *rawObj {
	v, ok := o.vals[k]
	if !ok {
		return nil
	}
	sub, err := parseRawObj(v)
	if err != nil {
		return nil
	}
	return sub
}

// array is the value at k when it's an array.
func (o *rawObj) array(k string) ([]json.RawMessage, bool) {
	var a []json.RawMessage
	v, ok := o.vals[k]
	if !ok || json.Unmarshal(v, &a) != nil || a == nil {
		return nil, false
	}
	return a, true
}

func (o *rawObj) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(jsonText(k, ""))
		b.WriteByte(':')
		if err := json.Compact(&b, o.vals[k]); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// indented is v as JSON.stringify(v, null, indent) writes it.
func indented(v any, indent string) string {
	var b bytes.Buffer
	if err := json.Indent(&b, []byte(jsonText(v, "")), "", indent); err != nil {
		panic(err)
	}
	return b.String()
}
