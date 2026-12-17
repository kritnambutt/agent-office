package workers

import (
	"encoding/json"
	"os"
	"testing"
)

// testdata/dropnames.json is what the Node office names the same files (scripts/go-drops-vectors.ts).
func TestDropNameMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/dropnames.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Name, Type, Want string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := DropName(c.Name, c.Type); got != c.Want {
			t.Errorf("DropName(%q, %q) = %q, want %q", c.Name, c.Type, got, c.Want)
		}
	}
}
