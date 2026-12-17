package toys

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

type vectors struct {
	Points  [][3]any `json:"points"`
	Throws  [][2]any `json:"throws"`
	Jukebox []struct {
		Link  string `json:"link"`
		URL   string `json:"url"`
		Error string `json:"error"`
		Title string `json:"title"`
	} `json:"jukebox"`
}

func load(t *testing.T) vectors {
	b, err := os.ReadFile("testdata/toys.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPavedMatchesNode(t *testing.T) {
	for _, p := range load(t).Points {
		x, z, want := p[0].(float64), p[1].(float64), p[2].(bool)
		if got := Paved(x, z); got != want {
			t.Errorf("Paved(%v, %v) = %v, Node says %v", x, z, got, want)
		}
	}
}

func TestThrowOKMatchesNode(t *testing.T) {
	for _, tc := range load(t).Throws {
		n := tc[0].([]any)
		f := func(i int) float64 { return n[i].(float64) }
		th := Throw{f(0), f(1), f(2), f(3), f(4), f(5)}
		if got := ThrowOK(th); got != tc[1].(bool) {
			t.Errorf("ThrowOK(%v) = %v, Node says %v", th, got, tc[1])
		}
	}
}

func TestStreamLinksMatchNode(t *testing.T) {
	for _, j := range load(t).Jukebox {
		u, why := CheckStreamURL(j.Link)
		if u != j.URL || why != j.Error {
			t.Errorf("CheckStreamURL(%.40q) = %q, %q; Node says %q, %q", j.Link, u, why, j.URL, j.Error)
		}
		if j.URL != "" {
			if got := TrackTitle("stream", j.URL); got != j.Title {
				t.Errorf("TrackTitle(%q) = %q, Node says %q", j.URL, got, j.Title)
			}
		}
	}
}

func TestCourt(t *testing.T) {
	now := time.Unix(0, 0)
	c := NewCourt(func() time.Time { return now })
	if !c.Take("a") || c.Take("b") {
		t.Fatal("a takes it, b can't")
	}
	if c.Throw("a", Throw{0, 1, 0, 100, 0, 0}) {
		t.Fatal("too fast a throw")
	}
	if !c.Throw("a", Throw{0, 1, 0, 3, 4, 0}) {
		t.Fatal("a throws")
	}
	now = now.Add(time.Second)
	if s := c.State(); s.Shot == nil || s.Shot.Elapsed != 1000 || s.Shot.By != "a" {
		t.Fatalf("shot %+v", s.Shot)
	}
	if !c.Take("a") || !c.Left("a") || c.State().Holder != nil {
		t.Fatal("left with it: back under the hoop")
	}
}

func TestGarage(t *testing.T) {
	g := NewGarage(nil)
	if !g.Enter("a", 0, "driver") || g.Enter("b", 0, "driver") || !g.Enter("b", 0, "passenger") {
		t.Fatal("seats")
	}
	c := g.State()[0]
	if _, ok := g.Drive("b", 0, Pose{X: c.X, Z: c.Z}); ok {
		t.Fatal("only the driver drives")
	}
	p, ok := g.Drive("a", 0, Pose{X: c.X, Z: c.Z, RotY: 7, Speed: 99, Steer: -3})
	if !ok || p.Speed != 20 || p.Steer != -0.6 || p.RotY > 3.15 {
		t.Fatalf("drive %+v %v", p, ok)
	}
	if !g.Leave("a") || g.State()[0].Speed != 0 || g.State()[0].Driver != nil {
		t.Fatal("a car nobody drives stops")
	}
}

func TestJukebox(t *testing.T) {
	dir := t.TempDir()
	j := OpenJukebox(dir, nil)
	if changed, why := j.Play(nil, "https://Example.com", "ann"); !changed || why != "" || j.Title() != "example.com" {
		t.Fatalf("play stream: %v %q %q", changed, why, j.Title())
	}
	j.Skip("bob")
	if j.State().Track != "rainy-window" || j.State().Url != nil {
		t.Fatalf("skip from a stream: %+v", j.State())
	}
	if !j.Stop("bob") || j.Stop("bob") {
		t.Fatal("stop once")
	}
	again := OpenJukebox(dir, nil)
	if s := again.State(); s.On || s.Track != "rainy-window" || *s.By != "bob" {
		t.Fatalf("saved: %+v", s)
	}
	if _, why := j.Play("nope", nil, "x"); why != "The jukebox doesn't have that one" {
		t.Fatal(why)
	}
}

func TestDecorMatchesNode(t *testing.T) {
	b, _ := os.ReadFile("testdata/toys.json")
	var v struct {
		Placements [][2]json.RawMessage `json:"placements"`
		Images     [][2]json.RawMessage `json:"images"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	for _, pc := range v.Placements {
		var in map[string]any
		_ = json.Unmarshal(pc[0], &in)
		p, why := SanitizePlacement(in)
		var got any = why
		if why == "" {
			got = p
		}
		have, _ := json.Marshal(got)
		var want, gotV any
		_ = json.Unmarshal(pc[1], &want)
		_ = json.Unmarshal(have, &gotV)
		// The id, who and when are the store's, not the placement's.
		if m, ok := gotV.(map[string]any); ok {
			delete(m, "id")
			delete(m, "by")
			delete(m, "at")
		}
		w, _ := json.Marshal(want)
		g, _ := json.Marshal(gotV)
		if string(w) != string(g) {
			t.Errorf("SanitizePlacement(%s)\n got %s\nwant %s", pc[0], g, w)
		}
	}
	for _, im := range v.Images {
		var link string
		var want struct{ URL, Error string }
		_ = json.Unmarshal(im[0], &link)
		_ = json.Unmarshal(im[1], &want)
		if u, why := CheckImageURL(link); u != want.URL || why != want.Error {
			t.Errorf("CheckImageURL(%.40q) = %q %q, Node %q %q", link, u, why, want.URL, want.Error)
		}
	}
}
