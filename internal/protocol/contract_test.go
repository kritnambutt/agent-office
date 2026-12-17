package protocol

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Every message in the contract fixtures (tests/contract/fixtures, recorded from the Node office)
// decodes into its Go type and comes back as it went in: real messages, not only made-up ones.
// What the recording emptied (the dog, see tests/contract/normalize.ts) comes back with its
// required fields filled in with zeros, so only what went in is compared.
func TestContractMessagesRoundTrip(t *testing.T) {
	files, _ := filepath.Glob("../../tests/contract/fixtures/*.json")
	if len(files) == 0 {
		t.Fatal("no contract fixtures")
	}
	n := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var rec struct {
			Steps []struct {
				Step string
				Sent []struct {
					Who string
					Msg json.RawMessage
				}
				Got map[string][]json.RawMessage
			}
		}
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		check := func(side string, step string, m json.RawMessage) {
			var head struct{ T string }
			json.Unmarshal(m, &head)
			// A message the office doesn't know is sent on purpose, to see it's ignored.
			if _, ok := ClientMsgs[head.T]; side == "Client" && !ok {
				return
			}
			if err := roundTripKept(side, head.T, m); err != nil {
				t.Errorf("%s, %q: %s %s: %v", filepath.Base(f), step, side, head.T, err)
			}
			n++
		}
		for _, s := range rec.Steps {
			for _, x := range s.Sent {
				check("Client", s.Step, x.Msg)
			}
			for _, msgs := range s.Got {
				for _, m := range msgs {
					check("Server", s.Step, m)
				}
			}
		}
	}
	t.Logf("%d recorded messages round-tripped", n)
}

// roundTripKept is roundTrip, comparing only the fields that went in.
func roundTripKept(side, typ string, in []byte) error {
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
	openElements(a)
	if d := diff("", a, keep(a, b)); len(d) > 0 {
		return fmt.Errorf("comes back different at %v", d)
	}
	return nil
}

// wbKnown are the whiteboard element's fields WbElement has. The rest of an element is Excalidraw's
// own and open-ended ([k: string]: unknown in src/shared/whiteboard.ts): the Go office keeps
// elements whole as JSON (internal/toys.Element), not through this type, so only these are compared.
var wbKnown = map[string]bool{"id": true, "type": true, "version": true, "versionNonce": true, "isDeleted": true, "index": true, "updated": true, "fileId": true}

// openElements takes what WbElement doesn't name out of a message's whiteboard elements.
func openElements(m any) {
	obj, ok := m.(map[string]any)
	if !ok {
		return
	}
	lists := []any{obj["elements"]}
	if wb, ok := obj["whiteboard"].(map[string]any); ok {
		lists = append(lists, wb["elements"])
	}
	if obj["t"] != "wb.update" && obj["whiteboard"] == nil {
		return
	}
	for _, l := range lists {
		items, _ := l.([]any)
		for _, it := range items {
			if el, ok := it.(map[string]any); ok {
				for k := range el {
					if !wbKnown[k] {
						delete(el, k)
					}
				}
			}
		}
	}
}

// keep is b with only the keys a has, all the way down.
func keep(a, b any) any {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		out := map[string]any{}
		for k := range am {
			if v, ok := bm[k]; ok {
				out[k] = keep(am[k], v)
			}
		}
		return out
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok && len(al) == len(bl) {
		out := make([]any, len(bl))
		for i := range bl {
			out[i] = keep(al[i], bl[i])
		}
		return out
	}
	return b
}
