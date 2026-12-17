package auth

import (
	"regexp"
	"testing"
	"time"
)

func TestPairCode(t *testing.T) {
	a := newAuth(t)
	now := time.Unix(1_800_000_000, 0)
	code, until := a.PairCode("acc1", now)
	if !regexp.MustCompile(`^\d{6}$`).MatchString(code) || !until.Equal(now.Add(PairTTL)) {
		t.Fatalf("code %q until %v", code, until)
	}
	if id, ok := a.UsePairCode(code, now.Add(time.Minute)); !ok || id != "acc1" {
		t.Fatalf("use: %q %v", id, ok)
	}
	if _, ok := a.UsePairCode(code, now.Add(time.Minute)); ok {
		t.Fatal("a code worked twice")
	}

	// Too late.
	late, _ := a.PairCode("", now)
	if _, ok := a.UsePairCode(late, now.Add(PairTTL)); ok {
		t.Fatal("an old code worked")
	}

	// The shared password's.
	shared, _ := a.PairCode("", now)
	if id, ok := a.UsePairCode(shared, now); !ok || id != "" {
		t.Fatalf("shared: %q %v", id, ok)
	}

	// Enough wrong guesses void every waiting code.
	waiting, _ := a.PairCode("acc2", now)
	wrong := "000000"
	if waiting == wrong {
		wrong = "000001"
	}
	for i := 0; i < MaxPairMisses; i++ {
		if _, ok := a.UsePairCode(wrong, now); ok {
			t.Fatal("a wrong code worked")
		}
	}
	if _, ok := a.UsePairCode(waiting, now); ok {
		t.Fatal("a code outlived the guessing")
	}
	// New codes work again afterwards.
	fresh, _ := a.PairCode("acc2", now)
	if _, ok := a.UsePairCode(fresh, now); !ok {
		t.Fatal("a fresh code didn't work")
	}
	if _, ok := a.UsePairCode("12345", now); ok {
		t.Fatal("five digits worked")
	}
}
