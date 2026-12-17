package prloop

import (
	"strings"
	"testing"
)

func TestNext(t *testing.T) {
	pr := func(checks, review, merge, head string) PR {
		return PR{Number: 7, Head: head, Base: "main", Checks: checks, Review: review, Mergeable: merge}
	}
	cases := []struct {
		name  string
		pr    PR
		rec   Record
		busy  bool
		want  Kind
		round int
		give  bool
		none  bool
	}{
		{name: "all green", pr: pr("pass", "APPROVED", "MERGEABLE", "a"), none: true},
		{name: "pending checks", pr: pr("pending", "", "UNKNOWN", "a"), none: true},
		{name: "checks fail", pr: pr("fail", "", "MERGEABLE", "a"), want: CI, round: 1},
		{name: "busy waits", pr: pr("fail", "", "MERGEABLE", "a"), busy: true, none: true},
		{name: "same commit sent once", pr: pr("fail", "", "MERGEABLE", "a"), rec: Record{Rounds: 1, Sent: []string{"ci@a"}}, none: true},
		{name: "new commit still failing", pr: pr("fail", "", "MERGEABLE", "b"), rec: Record{Rounds: 1, Sent: []string{"ci@a"}}, want: CI, round: 2},
		{name: "conflict first", pr: pr("fail", "CHANGES_REQUESTED", "CONFLICTING", "a"), want: Conflict, round: 1},
		{name: "then checks", pr: pr("fail", "CHANGES_REQUESTED", "CONFLICTING", "a"), rec: Record{Rounds: 1, Sent: []string{"conflict@a"}}, want: CI, round: 2},
		{name: "review", pr: pr("pass", "CHANGES_REQUESTED", "MERGEABLE", "a"), want: Review, round: 1},
		{name: "review not again on a push", pr: pr("pass", "CHANGES_REQUESTED", "MERGEABLE", "b"), rec: Record{Rounds: 1, Sent: []string{"review"}}, none: true},
		{name: "rounds spent: ask a person", pr: pr("fail", "", "MERGEABLE", "d"), rec: Record{Rounds: 3, Sent: []string{"ci@a", "ci@b", "ci@c"}}, give: true, want: CI},
		{name: "asked a person once", pr: pr("fail", "", "MERGEABLE", "e"), rec: Record{Rounds: 3, GaveUp: true}, none: true},
		{name: "no head still keys", pr: pr("fail", "", "", ""), want: CI, round: 1},
	}
	for _, c := range cases {
		d, ok := Next(c.pr, c.rec, c.busy)
		if c.none {
			if ok {
				t.Errorf("%s: got %+v, want nothing", c.name, d)
			}
			continue
		}
		if !ok || d.Kind != c.want || d.Round != c.round || d.GiveUp != c.give {
			t.Errorf("%s: got %+v ok=%v, want %s round %d giveUp %v", c.name, d, ok, c.want, c.round, c.give)
		}
	}
}

func TestPruneAndApply(t *testing.T) {
	r := Record{}
	p := PR{Number: 3, Head: "a", Checks: "fail", Review: "CHANGES_REQUESTED"}
	d, _ := Next(p, r, false)
	r.Apply(d, "w1")
	d, _ = Next(p, r, false)
	r.Apply(d, "w1")
	if r.Rounds != 2 || len(r.Sent) != 2 {
		t.Fatalf("after two: %+v", r)
	}
	// The reviewer approved and checks pass: nothing's left to remember, but rounds stay spent.
	p.Checks, p.Review = "pass", "APPROVED"
	if !r.Prune(p) || len(r.Sent) != 0 || r.Rounds != 2 {
		t.Fatalf("prune: %+v", r)
	}
	// A new request for changes is sent again.
	p.Review = "CHANGES_REQUESTED"
	if d, ok := Next(p, r, false); !ok || d.Kind != Review || d.Round != 3 {
		t.Fatalf("again: %+v %v", d, ok)
	}
}

func TestMessageAndStore(t *testing.T) {
	m := Message(Decision{Kind: Conflict, Round: 2}, PR{Number: 9, Base: "dev"})
	for _, want := range []string{"#9", "origin/dev", "Round 2 of 3", "force-push"} {
		if !strings.Contains(m, want) {
			t.Errorf("message lacks %q: %s", want, m)
		}
	}
	dir := t.TempDir()
	s := Open(dir)
	s.Put(4, Record{Worker: "w", Rounds: 1, Sent: []string{"ci@x"}})
	if got := Open(dir).Get(4); got.Rounds != 1 || got.Sent[0] != "ci@x" {
		t.Fatalf("reload: %+v", got)
	}
	s.Forget([]int{4})
	if got := Open(dir).Get(4); got.Rounds != 0 {
		t.Fatalf("forget: %+v", got)
	}
}
