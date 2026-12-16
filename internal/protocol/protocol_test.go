package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol/internal/gogen"
)

func TestGeneratedCodeIsUpToDate(t *testing.T) {
	schema, err := os.ReadFile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	want, raw, err := gogen.Generate(schema)
	if err != nil {
		t.Fatal(err)
	}
	have, _ := os.ReadFile("protocol_gen.go")
	if !bytes.Equal(have, want) {
		t.Fatal("protocol_gen.go is out of date: go generate ./internal/protocol")
	}
	if len(raw) > 0 {
		t.Errorf("shapes left as json.RawMessage, which want a mapping in gogen: %v", raw)
	}
}

// roundTrip decodes a message into its Go type and encodes it again, and says where the JSON
// that comes back differs from what went in.
func roundTrip(side, typ string, in []byte) error {
	reg := ClientMsgs
	if side == "Server" {
		reg = ServerMsgs
	}
	mk, ok := reg[typ]
	if !ok {
		return fmt.Errorf("no Go type for %s message %q", side, typ)
	}
	v := mk()
	if err := json.Unmarshal(in, v); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	again, err := marshal(v)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	var a, b any
	json.Unmarshal(in, &a)
	json.Unmarshal(again, &b)
	if d := diff("", a, b); len(d) > 0 {
		return fmt.Errorf("comes back different at %v", d)
	}
	return nil
}

func diff(at string, a, b any) []string {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		keys := map[string]bool{}
		for k := range am {
			keys[k] = true
		}
		for k := range bm {
			keys[k] = true
		}
		var out []string
		for k := range keys {
			out = append(out, diff(at+"."+k, am[k], bm[k])...)
		}
		sort.Strings(out)
		return out
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok && len(al) == len(bl) {
		var out []string
		for i := range al {
			out = append(out, diff(fmt.Sprintf("%s[%d]", at, i), al[i], bl[i])...)
		}
		return out
	}
	if !reflect.DeepEqual(a, b) {
		return []string{fmt.Sprintf("%s (%v → %v)", at, a, b)}
	}
	return nil
}

// Every message type, with only its required fields and with all of them, comes back from Go as it went in.
func TestEveryMessageTypeRoundTrips(t *testing.T) {
	schema, _ := os.ReadFile("schema.json")
	samples, err := gogen.Samples(schema)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range samples {
		for _, in := range [][]byte{s.Min, s.Full} {
			if err := roundTrip(s.Side, s.T, in); err != nil {
				t.Errorf("%s %s %s: %v", s.Side, s.T, in, err)
			}
		}
	}
	if n := len(ClientMsgs) + len(ServerMsgs); n != len(samples) {
		t.Errorf("%d message types registered, %d in the schema", n, len(samples))
	}
	t.Logf("%d client and %d server message types", len(ClientMsgs), len(ServerMsgs))
}
