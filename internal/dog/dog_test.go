package dog

import (
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

type pose struct {
	X, Z, Heading float64
	Moving        bool
}

func TestMatchesNode(t *testing.T) {
	b, err := os.ReadFile("testdata/nav.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Spots  [][]json.RawMessage `json:"spots"`
		Routes [][]json.RawMessage `json:"routes"`
		Legs   [][]json.RawMessage `json:"legs"`
		Names  [][2]string         `json:"names"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	samePts := func(a, b []Pt) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if !near(a[i][0], b[i][0]) || !near(a[i][1], b[i][1]) {
				return false
			}
		}
		return true
	}
	for i, s := range v.Spots {
		var wing int
		var p, want Pt
		var walk bool
		_ = json.Unmarshal(s[0], &wing)
		_ = json.Unmarshal(s[1], &p)
		_ = json.Unmarshal(s[2], &walk)
		_ = json.Unmarshal(s[3], &want)
		g := OfficeGrid(wing)
		if g.Walkable(p[0], p[1]) != walk {
			t.Errorf("spot %d %v (wing %d): walkable %v, Node %v", i, p, wing, !walk, walk)
		}
		if got, _ := g.NearestWalkable(p); !samePts([]Pt{got}, []Pt{want}) {
			t.Errorf("spot %d %v: nearest %v, Node %v", i, p, got, want)
		}
	}
	for i, r := range v.Routes {
		var wing int
		var a, b Pt
		var want []Pt
		_ = json.Unmarshal(r[0], &wing)
		_ = json.Unmarshal(r[1], &a)
		_ = json.Unmarshal(r[2], &b)
		_ = json.Unmarshal(r[3], &want)
		if got := OfficeGrid(wing).Route(a, b); !samePts(got, want) {
			t.Errorf("route %d %v→%v (wing %d): %v, Node %v", i, a, b, wing, got, want)
		}
	}
	for i, l := range v.Legs {
		var path []Pt
		var speed, tt float64
		var face *float64
		var want pose
		_ = json.Unmarshal(l[0], &path)
		_ = json.Unmarshal(l[1], &speed)
		_ = json.Unmarshal(l[2], &face)
		_ = json.Unmarshal(l[3], &tt)
		_ = json.Unmarshal(l[4], &want)
		got := At(path, speed, face, tt)
		if !near(got.X, want.X) || !near(got.Z, want.Z) || !near(got.Heading, want.Heading) || got.Moving != want.Moving {
			t.Errorf("leg %d: %+v, Node %+v", i, got, want)
		}
	}
	for _, n := range v.Names {
		if got := CleanName(n[0]); got != n[1] {
			t.Errorf("name %q: %q, Node %q", n[0], got, n[1])
		}
	}
}

// A dog on a floor with one worker that needs input runs to its desk and barks; a pat stops it.
func TestDay(t *testing.T) {
	floor := "alpha"
	workers := []protocol.WorkerInfo{{Id: "w1", DeskId: "desk-3", Status: "working"}}
	sent := make(chan protocol.DogState, 64)
	d := New(floor, t.TempDir(), Env{
		Workers: func() []protocol.WorkerInfo { return workers },
		People:  func() []protocol.PeerInfo { return nil },
		Send:    func(s protocol.DogState) { sent <- s },
		Run:     func(fn func()) { fn() },
	})
	defer d.Stop()
	workers[0].Status = "needs_input"
	d.OnWorker(workers[0])
	select {
	case s := <-sent:
		if s.Act != "bark" || s.WorkerId == nil || *s.WorkerId != "w1" || len(s.Path) < 2 {
			t.Fatalf("not off to bark: %+v", s)
		}
		k, _ := deskByID("desk-3")
		end := s.Path[len(s.Path)-1]
		if dist(Pt{end[0], end[1]}, Pt{k.x, k.z}) > 2.5 {
			t.Fatalf("barks at %v, the desk is at %v,%v", end, k.x, k.z)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("it never ran to the desk")
	}
	if d.Rename("  Rex\x00 ") != "Rex" || d.Rename("") == "" {
		t.Fatal("rename")
	}
	if d.SetBreed("wolf") || !d.SetBreed("pug") || d.SetCoat(7.0) || !d.SetCoat(6.0) {
		t.Fatal("breed and coat")
	}
}

func TestDealtAsTheNodeOfficeDealsIt(t *testing.T) {
	for id, want := range map[string]struct {
		name  string
		coat  int
		breed string
	}{
		"alpha": {"Maple", 1, "corgi"}, "beta": {"Peanut", 1, "corgi"}, "agent-office": {"Biscuit", 0, "shiba"},
		"my-app-2": {"Pepper", 0, "pug"}, "ünïcode": {"Biscuit", 1, "pup"}, "x": {"Biscuit", 0, "dachshund"},
	} {
		if name, coat, breed := Defaults(id); name != want.name || coat != want.coat || breed != want.breed {
			t.Errorf("%s: got %s/%v/%s, want %+v", id, name, coat, breed, want)
		}
	}
}
