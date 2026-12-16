package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

type heard struct {
	mu     sync.Mutex
	states []protocol.UsageState
	toasts []string
}

func (h *heard) state(s protocol.UsageState) {
	h.mu.Lock()
	h.states = append(h.states, s)
	h.mu.Unlock()
}
func (h *heard) toast(text, level string) {
	h.mu.Lock()
	h.toasts = append(h.toasts, level+" "+text)
	h.mu.Unlock()
}
func (h *heard) counts() (int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.states), len(h.toasts)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestTheLedgerBooksSpendAndKeepsIt(t *testing.T) {
	dir := t.TempDir()
	budget := 1.0
	h := &heard{}
	l := NewLedger(dir, &budget, true, h.state, h.toast)
	if s := l.State(); s.Total.Cost != 0 || s.Day != time.Now().Format("2006-01-02") || *s.Budget != 1 || !s.PauseHiring {
		t.Fatalf("fresh %+v", s)
	}
	l.Add(protocol.Usage{})
	l.Add(protocol.Usage{Input: 10, Output: 5, Cost: 0.4, Calls: 1})
	l.Add(protocol.Usage{Input: 1, Cost: 0.3, Calls: 1})
	if l.HiringPaused() != "" {
		t.Fatal("paused under budget")
	}
	// One state, a moment after a burst.
	eventually(t, "the state", func() bool { n, _ := h.counts(); return n == 1 })
	if s := h.states[0]; s.Total.Input != 11 || s.Today.Calls != 2 || s.Today.Cost != 0.7 {
		t.Fatalf("heard %+v", s)
	}

	// Over budget: one warning a day, and no hiring.
	l.Add(protocol.Usage{Cost: 0.5, Calls: 1})
	l.Add(protocol.Usage{Cost: 0.5, Calls: 1})
	eventually(t, "the warning", func() bool { _, n := h.counts(); return n == 1 })
	if h.toasts[0] != "warn 💸 Today's spend passed the $1.00 budget ($1.20) — no new hires until tomorrow" {
		t.Fatalf("warned %q", h.toasts[0])
	}
	if got := l.HiringPaused(); got != "Today's $1.00 budget is spent — no new hires until tomorrow" {
		t.Fatalf("paused %q", got)
	}
	l.Close()
	time.Sleep(50 * time.Millisecond)
	if _, n := h.counts(); n != 1 {
		t.Fatal("warned twice")
	}

	// Written on close, in Node's form, and read back by the next office.
	b, err := os.ReadFile(filepath.Join(dir, "usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Total Counts            `json:"total"`
		Days  map[string]Counts `json:"days"`
	}
	if json.Unmarshal(b, &saved) != nil || saved.Total.Calls != 4 || len(saved.Days) != 1 || !strings.HasPrefix(string(b), "{\n  \"total\"") {
		t.Fatalf("usage.json:\n%s", b)
	}
	next := NewLedger(dir, nil, false, func(protocol.UsageState) {}, func(string, string) {})
	defer next.Close()
	if s := next.State(); s.Total.Calls != 4 || s.Today.Cost != saved.Total.Cost || s.Budget != nil {
		t.Fatalf("reopened %+v", s)
	}
	if next.HiringPaused() != "" {
		t.Fatal("paused with no budget")
	}
	if days := next.Days(); len(days) != 1 || days[time.Now().Format("2006-01-02")].Calls != 4 {
		t.Fatalf("days %+v", days)
	}
}

// Only the last 90 days are kept; a corrupt file or a bad day starts fresh.
func TestTheLedgerKeepsNinetyDays(t *testing.T) {
	dir := t.TempDir()
	days := map[string]Counts{"not a day": {Calls: 9}}
	start := time.Now().AddDate(0, 0, -100)
	for i := range 100 {
		days[start.AddDate(0, 0, i).Format("2006-01-02")] = Counts{Calls: 1}
	}
	b, _ := json.Marshal(map[string]any{"total": Counts{Calls: 100}, "days": days})
	if err := os.WriteFile(filepath.Join(dir, "usage.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewLedger(dir, nil, false, func(protocol.UsageState) {}, func(string, string) {})
	if len(l.days) != 100 {
		t.Fatalf("read %d days", len(l.days))
	}
	l.Add(protocol.Usage{Calls: 1})
	l.Close()
	if len(l.days) != keepDays {
		t.Fatalf("kept %d days", len(l.days))
	}
	if _, ok := l.days[start.Format("2006-01-02")]; ok {
		t.Fatal("kept the oldest day")
	}

	if err := os.WriteFile(filepath.Join(dir, "usage.json"), []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := NewLedger(dir, nil, false, func(protocol.UsageState) {}, func(string, string) {})
	defer fresh.Close()
	if s := fresh.State(); s.Total.Calls != 0 {
		t.Fatalf("corrupt file read as %+v", s)
	}
}
