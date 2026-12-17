package board

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
)

func team(t *testing.T) *Board {
	t.Helper()
	b, err := Create(t.TempDir(), "ada's swarm", "Ship it")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"bo", "cy", "di", "ed", "fy"} {
		b.Join(n, "Builder", "", "part")
		b.Post("office", "", n+" joined as Builder.")
	}
	return b
}

func TestLanesComeFromTheBoardAndWhatTheOfficeSaw(t *testing.T) {
	b := team(t)
	now := time.Unix(10_000, 0)
	b.Leave("ed")
	ctx, cancel := context.WithCancel(context.Background())
	held := make(chan struct{})
	go func() { b.Wait(ctx, "fy", -1); close(held) }()
	for b.waitingNow("fy") == 0 {
		time.Sleep(time.Millisecond)
	}
	seen := map[string]Seen{
		"bo": {"working", now.Add(-time.Minute)},
		"cy": {"working", now.Add(-15 * time.Minute)},
		"di": {"idle", now.Add(-5 * time.Minute)},
	}
	lanes := b.Lanes(func(a string) (Seen, bool) { s, ok := seen[a]; return s, ok }, now, 10*time.Minute, 3*time.Minute)
	want := map[string]string{"bo": LaneWorking, "cy": LaneQuiet, "di": LaneStalled, "ed": LaneDone, "fy": LaneWaiting}
	if len(lanes) != 5 || lanes[0].Agent != "bo" || lanes[4].Agent != "fy" {
		t.Fatalf("in the order they joined: %+v", lanes)
	}
	for _, l := range lanes {
		if l.State != want[l.Agent] {
			t.Errorf("%s: %s, want %s", l.Agent, l.State, want[l.Agent])
		}
	}
	cancel()
	<-held
	if b.waitingNow("fy") != 0 {
		t.Fatal("no longer waiting")
	}
}

func (b *Board) waitingNow(a string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.waiting[a]
}

func TestMonitorNudgesOncePerSpellOnAFakeClock(t *testing.T) {
	b := team(t)
	clock := time.Unix(10_000, 0)
	last := clock
	var nudged []string
	m := &Monitor{
		Board: b,
		Seen: func(a string) (Seen, bool) {
			if a == "bo" {
				return Seen{"working", last}, true
			}
			return Seen{"working", clock}, true
		},
		Nudge: func(l Lane, text string) { nudged = append(nudged, l.Agent+": "+text) },
		Now:   func() time.Time { return clock },
	}
	if _, n := m.Check(); len(n) != 0 {
		t.Fatalf("nobody's quiet yet: %v", n)
	}
	clock = clock.Add(11 * time.Minute)
	if _, n := m.Check(); len(n) != 1 || n[0].Agent != "bo" {
		t.Fatalf("bo went quiet: %v", n)
	}
	clock = clock.Add(time.Minute)
	if _, n := m.Check(); len(n) != 0 {
		t.Fatal("one nudge a spell")
	}
	last = clock // bo is back
	m.Check()
	clock = clock.Add(11 * time.Minute)
	m.Check()
	last = clock
	m.Check()
	clock = clock.Add(11 * time.Minute)
	if _, n := m.Check(); len(n) != 0 {
		t.Fatal("at most two nudges a worker")
	}
	if len(nudged) != 2 || !strings.HasPrefix(nudged[0], "bo: You've been quiet for 11 minutes") {
		t.Fatalf("%v", nudged)
	}
	control := 0
	for _, p := range b.Read("x", 0) {
		if p.Kind == "control" && p.Agent == "monitor" && strings.HasPrefix(p.Text, "@bo ") {
			control++
		}
	}
	if control != 2 {
		t.Fatalf("each nudge is posted: %d", control)
	}
}

func TestNarratorSumsUpEveryFewPosts(t *testing.T) {
	b := team(t)
	clock := time.Unix(10_000, 0)
	var got [][]agyswarm.Post
	n := &Narrator{Board: b, Every: 8, Now: func() time.Time { return clock }, Summarize: func(_ context.Context, ps []agyswarm.Post) (string, error) {
		got = append(got, ps)
		return "bo and cy are halfway.", nil
	}}
	// The five joins are already there: not enough, and not long enough.
	if ok, _ := n.Tick(context.Background()); ok {
		t.Fatal("too soon")
	}
	for range 3 {
		b.Post("bo", "", "progress")
	}
	if ok, _ := n.Tick(context.Background()); !ok || len(got[0]) != 8 {
		t.Fatalf("8 posts: %v %v", ok, got)
	}
	b.Post("monitor", "control", "@cy nudge")
	b.Post("cy", "", "on it")
	if ok, _ := n.Tick(context.Background()); ok {
		t.Fatal("one new post isn't enough")
	}
	b.Post("cy", "", "two")
	b.Post("cy", "", "three")
	clock = clock.Add(11 * time.Minute)
	if ok, _ := n.Tick(context.Background()); !ok || len(got[1]) != 3 {
		t.Fatalf("three after the gap, the monitor's left out: %v", got)
	}
	last := b.Read("x", 0)
	if p := last[len(last)-1]; p.Agent != "narrator" || p.Kind != "summary" {
		t.Fatalf("%+v", p)
	}
}
