package arcade

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

type vectors struct {
	Checks []struct {
		Frame any             `json:"frame"`
		OK    json.RawMessage `json:"ok"`
	} `json:"checks"`
	Levels [][2]float64 `json:"levels"`
	Clears [][4]float64 `json:"clears"`
}

func load(t *testing.T) vectors {
	t.Helper()
	b, err := os.ReadFile("testdata/arcade.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMatchesNode(t *testing.T) {
	v := load(t)
	for i, c := range v.Checks {
		f, ok := CheckFrame(c.Frame)
		want := strings.TrimSpace(string(c.OK))
		if !ok {
			if want != "null" {
				t.Errorf("frame %d: refused, Node took it", i)
			}
			continue
		}
		var w protocol.CabinetFrame
		if err := json.Unmarshal(c.OK, &w); err != nil || !reflect.DeepEqual(f, w) {
			t.Errorf("frame %d: %+v, Node %s", i, f, want)
		}
	}
	for _, l := range v.Levels {
		if got := LevelFor(l[0]); got != l[1] {
			t.Errorf("level for %v: %v, Node %v", l[0], got, l[1])
		}
	}
	for _, c := range v.Clears {
		got := clearPointsFor(c[0], c[1], c[2])
		if math.IsInf(got, -1) {
			got = -1
		}
		if got != c[3] {
			t.Errorf("clear points %v: %v, Node %v", c[:3], got, c[3])
		}
	}
}

func frame(score, lines, pieces float64, state string) protocol.CabinetFrame {
	return protocol.CabinetFrame{Cells: strings.Repeat("0", 200), Next: 1, Score: score, Lines: lines, Level: LevelFor(lines), Pieces: pieces, State: protocol.PlayState(state)}
}

func TestGames(t *testing.T) {
	dir := t.TempDir()
	changed := make(chan *protocol.HighScore, 4)
	a := New(OpenHighScores(dir), func(first *protocol.HighScore, floor string) {
		if first != nil && floor != "alpha" {
			t.Errorf("first place on %q", floor)
		}
		changed <- first
	})
	ada := Player{Owner: "name:ada", Name: "ada", Color: "#112233", Connection: "c1"}
	id := a.Start(ada, nil)
	if !a.Counts(id) {
		t.Fatal("a first game should count")
	}
	if got := a.Frame(id, frame(30, 0, 1, "play"), "alpha"); got != OK {
		t.Fatalf("a fair frame: %v", got)
	}
	// Stepping away puts it up, and coming back resumes it.
	a.Leave(id, "alpha")
	if again := a.Start(ada, id); again != id {
		t.Fatal("not resumed")
	}
	a.Flush()
	if first := <-changed; first == nil || first.Score != 30 || first.Name != "ada" {
		t.Fatalf("first: %+v", first)
	}
	// Scoring more than its pieces could voids the game.
	if got := a.Frame(id, frame(5000, 0, 2, "play"), "alpha"); got != Void {
		t.Fatalf("an impossible frame: %v", got)
	}
	if a.Counts(id) || a.Frame(id, frame(5000, 0, 3, "play"), "alpha") != None {
		t.Fatal("a void game is gone")
	}
	// Too many new games in a row don't count.
	for range GameBurst {
		a.Start(ada, nil)
	}
	if a.Counts(a.Start(ada, nil)) {
		t.Fatal("too many games in a row counted")
	}
	// A game over goes on the table by itself, after RecordEvery.
	bob := Player{Owner: "name:bob", Name: "bob", Color: "#445566"}
	g := a.Start(bob, nil)
	if a.Frame(g, frame(60, 0, 2, "over"), "alpha") != OK {
		t.Fatal("a game over")
	}
	select {
	case first := <-changed:
		if first == nil || first.Name != "bob" {
			t.Fatalf("bob's game: %+v", first)
		}
	case <-time.After(3 * RecordEvery):
		t.Fatal("the table never changed")
	}
	// Saved for the next office.
	top := OpenHighScores(dir).Top()
	if len(top) != 2 || top[0].Name != "bob" || top[1].Name != "ada" {
		t.Fatalf("saved: %+v", top)
	}
	if _, err := os.Stat(filepath.Join(dir, "arcade.json")); err != nil {
		t.Fatal(err)
	}
}

func TestRecord(t *testing.T) {
	h := OpenHighScores(t.TempDir())
	s := func(game, name string, score float64) protocol.HighScore {
		return protocol.HighScore{Game: game, Name: name, Color: "#000000", Score: score, Level: 1}
	}
	if changed, first := h.Record(s("aaaaaaaa", "ada", 0)); changed || first != nil {
		t.Fatal("a zero score went up")
	}
	if _, first := h.Record(s("aaaaaaaa", "ada", 10)); first == nil {
		t.Fatal("the first score takes first place")
	}
	if changed, _ := h.Record(s("aaaaaaaa", "ada", 5)); changed {
		t.Fatal("a game's score went down")
	}
	if changed, _ := h.Record(s("aaaaaaaa", "eve", 50)); changed {
		t.Fatal("someone else's game changed hands")
	}
	for i := range ScoresKept + 2 {
		h.Record(s(strings.Repeat(string(rune('b'+i)), 8), "x", float64(20+i)))
	}
	if top := h.Top(); len(top) != ScoresKept || top[len(top)-1].Score != 22 {
		t.Fatalf("table: %+v", top)
	}
}
