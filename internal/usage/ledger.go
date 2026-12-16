package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// keepDays is how many days of spend the ledger keeps.
const keepDays = 90

var dayKey = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func localDay(t time.Time) string { return t.Local().Format("2006-01-02") }

// USD is an amount as the office writes one: $1.50.
func USD(n float64) string { return fmt.Sprintf("$%.2f", n) }

// Ledger is what the office has spent, all time and per day (usage.json), so totals survive
// restarts and outlive the workers they came from. Spend lands on the day it is read, which is the
// day it happened unless the office was down at the time.
type Ledger struct {
	file string
	// budget is the daily budget in USD, nil for none; pauseHiring refuses new hires for the rest of
	// the day once it's spent.
	budget      *float64
	pauseHiring bool
	onChange    func(protocol.UsageState)
	toast       func(text, level string)
	now         func() time.Time

	mu        sync.Mutex
	total     Counts
	days      map[string]Counts
	warnedDay string
	shownDay  string
	saveTimer *time.Timer
	emitTimer *time.Timer
	stop      chan struct{}
}

// NewLedger opens the ledger in dataDir. onChange hears its state (a moment after it changes, and
// at midnight), toast warns once a day when the budget is spent.
func NewLedger(dataDir string, budget *float64, pauseHiring bool, onChange func(protocol.UsageState), toast func(text, level string)) *Ledger {
	l := &Ledger{file: filepath.Join(dataDir, "usage.json"), budget: budget, pauseHiring: pauseHiring, onChange: onChange, toast: toast,
		now: time.Now, days: map[string]Counts{}, stop: make(chan struct{})}
	l.load()
	l.shownDay = localDay(l.now())
	// Midnight: "today" starts over and a paused office hires again.
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-tick.C:
			}
			l.mu.Lock()
			if localDay(l.now()) != l.shownDay {
				l.emit()
			}
			l.mu.Unlock()
		}
	}()
	return l
}

// State is the spend as the office shows it.
func (l *Ledger) State() protocol.UsageState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state()
}

// Days is what was spent each day the ledger keeps (YYYY-MM-DD, on the office's machine).
func (l *Ledger) Days() map[string]protocol.Usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]protocol.Usage, len(l.days))
	for day, c := range l.days {
		out[day] = c.usage()
	}
	return out
}

func (l *Ledger) state() protocol.UsageState {
	day := localDay(l.now())
	return protocol.UsageState{Total: l.total.usage(), Today: l.days[day].usage(), Day: day, Budget: l.budget, PauseHiring: l.pauseHiring}
}

func (l *Ledger) overBudget() bool {
	return l.budget != nil && l.days[localDay(l.now())].Cost >= *l.budget
}

// HiringPaused is why a new agent can't be hired right now, "" when it can.
func (l *Ledger) HiringPaused() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.pauseHiring || !l.overBudget() {
		return ""
	}
	return "Today's " + USD(*l.budget) + " budget is spent — no new hires until tomorrow"
}

// Add books spend.
func (l *Ledger) Add(delta protocol.Usage) {
	if IsZero(delta) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	day := localDay(l.now())
	l.total = countsOf(Add(l.total.usage(), delta, 1))
	l.days[day] = countsOf(Add(l.days[day].usage(), delta, 1))
	keys := slices.Sorted(maps.Keys(l.days))
	for _, d := range keys[:max(0, len(keys)-keepDays)] {
		delete(l.days, d)
	}
	l.save()
	l.emit()
	if l.budget != nil && l.overBudget() && l.warnedDay != day {
		l.warnedDay = day
		text := "💸 Today's spend passed the " + USD(*l.budget) + " budget (" + USD(l.days[day].Cost) + ")"
		if l.pauseHiring {
			text += " — no new hires until tomorrow"
		}
		go l.toast(text, "warn")
	}
}

// Close writes what's not written yet and stops the ledger's clock.
func (l *Ledger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.stop:
		return
	default:
		close(l.stop)
	}
	if l.emitTimer != nil {
		l.emitTimer.Stop()
	}
	if l.saveTimer != nil && l.saveTimer.Stop() {
		l.write()
	}
}

func (l *Ledger) emit() {
	if l.emitTimer != nil {
		return
	}
	l.emitTimer = time.AfterFunc(200*time.Millisecond, func() {
		l.mu.Lock()
		l.emitTimer = nil
		l.shownDay = localDay(l.now())
		state := l.state()
		l.mu.Unlock()
		l.onChange(state)
	})
}

func (l *Ledger) save() {
	if l.saveTimer != nil {
		return
	}
	l.saveTimer = time.AfterFunc(time.Second, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.saveTimer = nil
		l.write()
	})
}

// write saves the ledger; a disk that won't take it doesn't take the office down.
func (l *Ledger) write() {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	days := l.days
	if days == nil {
		days = map[string]Counts{}
	}
	if e.Encode(struct {
		Total Counts            `json:"total"`
		Days  map[string]Counts `json:"days"`
	}{l.total, days}) != nil {
		return
	}
	_ = os.WriteFile(l.file, bytes.TrimSuffix(b.Bytes(), []byte("\n")), 0o600)
}

// load reads usage.json; a corrupt one starts fresh.
func (l *Ledger) load() {
	b, err := os.ReadFile(l.file)
	if err != nil {
		return
	}
	var saved map[string]any
	if json.Unmarshal(b, &saved) != nil {
		return
	}
	if total := asCounts(saved["total"]); total != nil {
		l.total = *total
	}
	if days, ok := saved["days"].(map[string]any); ok {
		for day, u := range days {
			if c := asCounts(u); c != nil && dayKey.MatchString(day) {
				l.days[day] = *c
			}
		}
	}
}
