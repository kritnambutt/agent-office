package insight

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// testdata/insight.json is what the Node office's insight made of the same updates
// (scripts/go-insight-vectors.ts).
type vectors struct {
	Updates []struct {
		Now  float64             `json:"now"`
		Info protocol.WorkerInfo `json:"info"`
	} `json:"updates"`
	Steps []json.RawMessage `json:"steps"`
	Gone  json.RawMessage   `json:"gone"`
	Names [][2]string       `json:"names"`
}

func same(t *testing.T, what string, got any, want json.RawMessage) {
	t.Helper()
	g, _ := json.Marshal(got)
	var a, b any
	json.Unmarshal(g, &a)
	json.Unmarshal(want, &b)
	ga, _ := json.Marshal(a)
	wb, _ := json.Marshal(b)
	if string(ga) != string(wb) {
		t.Errorf("%s:\n got %s\nwant %s", what, ga, wb)
	}
}

func TestMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/insight.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	in := New()
	for i, u := range v.Updates {
		in.OnWorker(u.Info, u.Now)
		same(t, "after update "+string(rune('0'+i)), in.Of(u.Info), v.Steps[i])
	}
	in.OnWorkerGone("w1")
	same(t, "gone", in.Of(v.Updates[0].Info), v.Gone)
	for _, n := range v.Names {
		if got := ToolName(n[0]); got != n[1] {
			t.Errorf("ToolName(%q) = %q, want %q", n[0], got, n[1])
		}
	}
}
