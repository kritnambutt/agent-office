package gogen

import "encoding/json"

// Sample is a made-up message of each type: Min with only its required fields, Full with all of
// them (lists and records with one entry), for checking every message round-trips through Go.
type Sample struct {
	Side, T   string
	Min, Full json.RawMessage
}

// Samples is a sample of every message type in the schema.
func Samples(schema []byte) ([]Sample, error) {
	defs, err := load(schema)
	if err != nil {
		return nil, err
	}
	msgs, err := messages(defs)
	if err != nil {
		return nil, err
	}
	g := &gen{defs: defs}
	var out []Sample
	for _, m := range msgs {
		min, _ := json.Marshal(g.sample(m.S, false, 0))
		full, _ := json.Marshal(g.sample(m.S, true, 0))
		out = append(out, Sample{Side: m.Side, T: m.T, Min: min, Full: full})
	}
	return out, nil
}

func (g *gen) sample(s *Schema, full bool, depth int) any {
	s = g.get(s)
	if nn := withoutNull(s); nn != nil {
		if !full {
			return nil
		}
		return g.sample(nn, full, depth)
	}
	if e := g.stringEnum(s); e != nil {
		return e[0]
	}
	if len(s.AnyOf) > 0 {
		return g.sample(s.AnyOf[len(s.AnyOf)-1], full, depth)
	}
	ts := s.types()
	if len(ts) == 0 {
		return nil
	}
	switch ts[0] {
	case "string":
		return "x"
	case "number":
		return 7.5
	case "integer":
		return 7
	case "boolean":
		return true
	case "array":
		if items := s.tuple(); items != nil {
			out := []any{}
			for _, it := range items {
				out = append(out, g.sample(it, full, depth+1))
			}
			return out
		}
		if it := s.items(); full && depth < 4 && it != nil {
			return []any{g.sample(it, full, depth+1)}
		}
		return []any{}
	case "object":
		o := map[string]any{}
		for _, k := range s.Properties.Keys {
			if full || s.required(k) {
				o[k] = g.sample(s.Properties.Values[k], full, depth+1)
			}
		}
		if v := s.additional(); v != nil && s.Properties.Values == nil && full && depth < 4 {
			o["k"] = g.sample(v, full, depth+1)
		}
		return o
	}
	return nil
}
