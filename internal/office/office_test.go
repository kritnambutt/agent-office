package office

import (
	"math"
	"net/url"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// The vectors are what the TypeScript functions give for the same input (src/shared/dog.ts,
// avatar.ts and floors.ts).

func TestRestingDogIsDealtAsTheNodeOfficeDealsIt(t *testing.T) {
	for id, want := range map[string]struct {
		name  string
		coat  float64
		breed protocol.DogBreed
	}{
		"alpha": {"Maple", 1, "corgi"}, "beta": {"Peanut", 1, "corgi"}, "agent-office": {"Biscuit", 0, "shiba"},
		"my-app-2": {"Pepper", 0, "pug"}, "ünïcode": {"Biscuit", 1, "pup"}, "x": {"Biscuit", 0, "dachshund"},
	} {
		d := restingDog(id)
		if d.Name != want.name || d.Coat != want.coat || d.Breed != want.breed {
			t.Errorf("%s: got %s/%v/%s, want %s/%v/%s", id, d.Name, d.Coat, d.Breed, want.name, want.coat, want.breed)
		}
		if d.Act != "lie" || len(d.Path) != 1 || d.Speed != 0 {
			t.Errorf("%s: not lying on the rug: %+v", id, d)
		}
	}
}

func TestLookFromSeed(t *testing.T) {
	for seed, want := range map[string]protocol.Look{
		"a1b2c3d4e5": {Skin: 7, Hair: 8, Style: 2}, "0000000000": {Skin: 5, Hair: 3, Style: 1},
		"ffffffffff": {Skin: 5, Hair: 7, Style: 4}, "héllo": {Skin: 7, Hair: 3, Style: 1},
	} {
		if got := lookFromSeed(seed); got != want {
			t.Errorf("%s: got %+v, want %+v", seed, got, want)
		}
	}
}

func TestSanitizeLookKeepsWhatIsValid(t *testing.T) {
	fallback := protocol.Look{Skin: 1, Hair: 2, Style: 3}
	got := sanitizeLook(map[string]any{"skin": 7.0, "hair": 10.0, "style": "4"}, fallback)
	if want := (protocol.Look{Skin: 7, Hair: 2, Style: 3}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := sanitizeLook("nope", fallback); got != fallback {
		t.Errorf("not an object: got %+v", got)
	}
}

func TestNormalizeRepo(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/a/b.git": "a/b", "git@github.com:Owner/Repo": "Owner/Repo", "a/b/issues/12": "a/b",
		"nope": "", " https://github.com/a/b/ ": "a/b", "-a/b": "", "a/..": "", "ssh://git@github.com/x-y/z.z.git?x=1": "x-y/z.z",
	} {
		if got := normalizeRepo(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestJSNumber(t *testing.T) {
	for in, want := range map[string]float64{"3": 3, " 2.5 ": 2.5, "-1e3": -1000, "0x10": 16, "Infinity": math.Inf(1), "": 0} {
		if got := jsNumber(in); got != want {
			t.Errorf("%q: got %v, want %v", in, got, want)
		}
	}
	for _, in := range []string{"inf", "NaN", "1_000", "12px", "0x"} {
		if got := jsNumber(in); !math.IsNaN(got) {
			t.Errorf("%q: got %v, want NaN", in, got)
		}
	}
}

func TestSpotFromNeedsXAndZ(t *testing.T) {
	if s := spotFrom(url.Values{"x": {"1"}}); s != nil {
		t.Errorf("no z: got %+v", s)
	}
	s := spotFrom(url.Values{"x": {"100"}, "z": {"-2"}, "y": {"-1000"}, "rotY": {"1.5"}})
	if s == nil || s.X != 60 || s.Z != -2 || s.Y > -100 || s.RotY != 1.5 {
		t.Errorf("got %+v", s)
	}
}

func TestCalendarTheme(t *testing.T) {
	at := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 12, 0, 0, 0, time.UTC) }
	if th := calendarTheme(at(time.October, 3), 0); th == nil || *th != "halloween" {
		t.Errorf("October: %v", th)
	}
	if th := calendarTheme(at(time.December, 31), 0); th == nil || *th != "christmas" {
		t.Errorf("December: %v", th)
	}
	// New Year's Eve, but already the new year 13 hours ahead.
	if th := calendarTheme(time.Date(2026, time.December, 31, 12, 0, 0, 0, time.UTC), 13*60); th != nil {
		t.Errorf("January somewhere: %v", *th)
	}
}

func TestEmoteBucketLetsAFewThroughThenOneAtATime(t *testing.T) {
	b := emoteBucket{every: 1000, tokens: 3}
	n := 0
	for range 5 {
		if b.take(0) {
			n++
		}
	}
	if n != 3 {
		t.Errorf("a burst let %d through, want 3", n)
	}
	if b.take(500) || !b.take(1500) {
		t.Error("the bucket doesn't fill one every second")
	}
}

func TestJSTrim(t *testing.T) {
	if got := jsTrim("\u00a0\ufeff hi \u3000\n"); got != "hi" {
		t.Errorf("got %q", got)
	}
	// NEL isn't JavaScript whitespace.
	if got := jsTrim("\u0085x"); got != "\u0085x" {
		t.Errorf("got %q", got)
	}
}
