package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// StringOrList is a TypeScript `string | string[]`: One when it was a string, else Many.
type StringOrList struct {
	One  string
	Many []string
	// IsList is whether it's a list, so an empty one stays [] rather than becoming "".
	IsList bool
}

// MarshalJSON writes it back the way it came.
func (v StringOrList) MarshalJSON() ([]byte, error) {
	if v.IsList {
		if v.Many == nil {
			return []byte("[]"), nil
		}
		return marshal(v.Many)
	}
	return marshal(v.One)
}

// UnmarshalJSON reads a string or a list of them.
func (v *StringOrList) UnmarshalJSON(b []byte) error {
	*v = StringOrList{}
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) > 0 && t[0] == '[' {
		v.IsList = true
		return json.Unmarshal(b, &v.Many)
	}
	return json.Unmarshal(b, &v.One)
}

// marshal is json.Marshal without HTML escaping, as JSON.stringify writes it.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// marshalTuple writes a tuple's values as an array.
func marshalTuple(vals ...any) ([]byte, error) { return marshal(vals) }

// unmarshalTuple reads an array into a tuple's fields, which must be exactly as many.
func unmarshalTuple(b []byte, fields ...any) error {
	var items []json.RawMessage
	if err := json.Unmarshal(b, &items); err != nil {
		return err
	}
	if len(items) != len(fields) {
		return fmt.Errorf("protocol: a tuple of %d, not %d", len(fields), len(items))
	}
	for i, it := range items {
		if err := json.Unmarshal(it, fields[i]); err != nil {
			return err
		}
	}
	return nil
}

// marshalNameOr writes a name-or-object union: the object when there is one, else the name.
func marshalNameOr[T any](name string, obj *T) ([]byte, error) {
	if obj != nil {
		return marshal(obj)
	}
	return marshal(name)
}

// unmarshalNameOr reads a name-or-object union.
func unmarshalNameOr[T any](b []byte, name *string, obj **T) error {
	*name, *obj = "", nil
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) > 0 && t[0] == '"' {
		return json.Unmarshal(b, name)
	}
	*obj = new(T)
	return json.Unmarshal(b, *obj)
}
