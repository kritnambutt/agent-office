package office

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanLabelMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/labels.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text  any    `json:"text"`
		Clean string `json:"clean"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := cleanLabel(c.Text); got != c.Clean {
			t.Errorf("cleanLabel(%q) = %q, want %q", c.Text, got, c.Clean)
		}
	}
}

func TestFloorPlanKeepsItself(t *testing.T) {
	dir := t.TempDir()
	p := openFloorPlan(dir)
	if _, _, why := p.label("desk-3", "Docs", "#nope", "ada"); why != "" {
		t.Fatal(why)
	}
	if _, why := p.expand(); why != "" {
		t.Fatal(why)
	}
	if _, why := p.shrink(func(id string) bool { return id == "desk-18" }); why != "Someone's at Desk 18 back there: send them home first" {
		t.Fatalf("shrink: %q", why)
	}
	again := openFloorPlan(dir).state()
	if again.Wing != 1 || again.Labels["desk-3"].Text != "Docs" || again.Labels["desk-3"].Color != "#2b2d42" {
		t.Fatalf("read back: %+v", again)
	}
	// Signs over what isn't a desk, and rows past the back office's end, don't survive a read.
	os.WriteFile(filepath.Join(dir, "floorplan.json"), []byte(`{"wing":9.5,"labels":{"beanbag-1":{"text":"x"},"desk-1":{"text":"  "},"desk-2":{"text":"Ops","by":3}}}`), 0o600)
	got := openFloorPlan(dir).state()
	if got.Wing != 2 || len(got.Labels) != 1 || got.Labels["desk-2"].By != "?" {
		t.Fatalf("cleaned: %+v", got)
	}
}

func TestNaturalOrder(t *testing.T) {
	for _, c := range [][2]string{{"app2", "app10"}, {"Alpha", "beta"}, {"a", "ab"}, {"x9", "X10"}} {
		if !naturalLess(c[0], c[1]) || naturalLess(c[1], c[0]) {
			t.Errorf("%q should come before %q", c[0], c[1])
		}
	}
}
