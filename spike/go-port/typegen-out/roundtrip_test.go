package protocol

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// Every message type, with only its required fields and with all of them, decodes into its Go type
// and encodes back to the same JSON.
func TestRoundTrip(t *testing.T) {
	b, err := os.ReadFile("samples.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []struct {
		Side, T   string
		Min, Full json.RawMessage
	}
	if err := json.Unmarshal(b, &samples); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range samples {
		reg := ClientMsgs
		if s.Side == "Server" {
			reg = ServerMsgs
		}
		mk, ok := reg[s.T]
		if !ok {
			t.Errorf("%s %s: no Go type", s.Side, s.T)
			continue
		}
		for _, in := range []json.RawMessage{s.Min, s.Full} {
			v := mk()
			if err := json.Unmarshal(in, v); err != nil {
				t.Errorf("%s: decode: %v", s.T, err)
				continue
			}
			again, _ := json.Marshal(v)
			var a, b any
			json.Unmarshal(in, &a)
			json.Unmarshal(again, &b)
			if !reflect.DeepEqual(a, b) {
				t.Errorf("%s: round trip differs at %v", s.T, diffPaths("", a, b))
			}
			n++
		}
	}
	t.Logf("%d messages round-tripped (%d types)", n, len(samples))
}

func diffPaths(at string, a, b any) []string {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		var out []string
		for k := range am {
			out = append(out, diffPaths(at+"."+k, am[k], bm[k])...)
		}
		for k := range bm {
			if _, ok := am[k]; !ok {
				out = append(out, at+"."+k+" (added)")
			}
		}
		return out
	}
	as, aok := a.([]any)
	bs, bok := b.([]any)
	if aok && bok && len(as) == len(bs) {
		var out []string
		for i := range as {
			out = append(out, diffPaths(at+"[]", as[i], bs[i])...)
		}
		return out
	}
	if !reflect.DeepEqual(a, b) {
		return []string{at}
	}
	return nil
}
