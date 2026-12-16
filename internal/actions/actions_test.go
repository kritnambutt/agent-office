package actions

import (
	"encoding/json"
	"os"
	"testing"
)

// testdata/node.json is what src/shared/actions.ts makes of the same tool calls, commands and
// outputs (scripts/go-dsh-vectors.ts writes it).
func TestTheSameAsTheNodeOffice(t *testing.T) {
	raw, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Tools []struct {
			Tool   any
			Input  map[string]any
			Action string
		}
		Commands []struct{ Command, Action string }
		Outputs  []struct {
			Output string
			Failed bool
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	for _, c := range v.Tools {
		var in any
		if c.Input != nil {
			in = c.Input
		}
		if got := Tool(c.Tool, in); got != c.Action {
			t.Errorf("Tool(%v, %v) = %q, Node says %q", c.Tool, c.Input, got, c.Action)
		}
	}
	for _, c := range v.Commands {
		if got := Command(c.Command); got != c.Action {
			t.Errorf("Command(%q) = %q, Node says %q", c.Command, got, c.Action)
		}
	}
	for _, c := range v.Outputs {
		if got := OutputFailed(c.Output); got != c.Failed {
			t.Errorf("OutputFailed(%.40q) = %v, Node says %v", c.Output, got, c.Failed)
		}
	}
	if len(v.Tools) == 0 || len(v.Commands) == 0 || len(v.Outputs) == 0 {
		t.Fatal("no vectors")
	}
}
