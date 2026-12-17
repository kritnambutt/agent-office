// Package learn is how the office learns from its mistakes. A checker's FAIL, a run that ended still
// failing, or a note someone writes becomes a case, kept with one line to remember (its lesson).
// Lessons go into the briefs of later runs of the same workflow, so the mistake isn't made again,
// and the cases are what a skill is rewritten from (Revise: a rewrite of the whole SKILL.md, not a
// line added at its end) and judged against (Judge: the rewrite against the live one, on each case).
// A rewrite can go live at once on trial, to be kept or undone, or only once it has been judged
// better; every version is kept, so any of them can be made live again.
package learn

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	// MaxCases is how many cases a floor keeps; the oldest go first.
	MaxCases = 200
	// MaxReport and MaxLesson are how much of a report and a lesson a case keeps, in bytes.
	MaxReport = 2000
	MaxLesson = 240
)

// Cases are one floor's cases, in <data>/learn/cases.json.
type Cases struct {
	mu   sync.Mutex
	file string
	// Now is the clock, for tests.
	Now func() time.Time
}

// Open is the cases kept in dataDir.
func Open(dataDir string) *Cases {
	return &Cases{file: filepath.Join(dataDir, "learn", "cases.json"), Now: time.Now}
}

func (c *Cases) read() []protocol.LearnCase {
	var out []protocol.LearnCase
	if b, err := os.ReadFile(c.file); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

func (c *Cases) write(all []protocol.LearnCase) error {
	if len(all) > MaxCases {
		all = all[len(all)-MaxCases:]
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.file), 0o700); err != nil {
		return err
	}
	tmp := c.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.file)
}

// List is every case, the newest first.
func (c *Cases) List() []protocol.LearnCase {
	c.mu.Lock()
	defer c.mu.Unlock()
	all := c.read()
	slices.Reverse(all)
	if all == nil {
		all = []protocol.LearnCase{}
	}
	return all
}

// Add keeps a case, giving it an id, a time and, when it has none, a lesson taken from its report.
func (c *Cases) Add(k protocol.LearnCase) (protocol.LearnCase, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := make([]byte, 6)
	rand.Read(b)
	k.Id = hex.EncodeToString(b)
	k.At = float64(c.Now().UnixMilli())
	k.Report = Cut(strings.TrimSpace(k.Report), MaxReport)
	k.Goal = Cut(strings.TrimSpace(k.Goal), MaxReport)
	k.Lesson = Cut(oneLine(cmp.Or(k.Lesson, FirstLesson(k.Report))), MaxLesson)
	all := append(c.read(), k)
	return k, c.write(all)
}

// Update changes the case with id; false when there's none.
func (c *Cases) Update(id string, f func(*protocol.LearnCase)) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	all := c.read()
	for i := range all {
		if all[i].Id == id {
			f(&all[i])
			return true, c.write(all)
		}
	}
	return false, nil
}

// Open cases are the ones not dismissed, the newest first, at most n.
func (c *Cases) Open(n int) []protocol.LearnCase {
	var out []protocol.LearnCase
	for _, k := range c.List() {
		if k.Dismissed == nil || !*k.Dismissed {
			out = append(out, k)
		}
		if len(out) == n {
			break
		}
	}
	return out
}

// Lessons are up to n lessons for a run of workflow (any workflow's when it's ""), the newest first,
// each once: the ones from runs of that workflow, then notes that name none.
func (c *Cases) Lessons(workflow string, n int) []string {
	var out []string
	for _, k := range c.Open(MaxCases) {
		w := ""
		if k.Workflow != nil {
			w = *k.Workflow
		}
		if workflow != "" && w != "" && w != workflow {
			continue
		}
		if k.Lesson != "" && !slices.Contains(out, k.Lesson) {
			out = append(out, k.Lesson)
		}
		if len(out) == n {
			break
		}
	}
	return out
}

var verdictLine = regexp.MustCompile(`(?i)^[\s*#>\-]*(pass|fail)\b[\s:.\-–—]*`)

// FirstLesson is a lesson from a report alone: its first line that says something, past the verdict.
func FirstLesson(report string) string {
	for _, line := range strings.Split(report, "\n") {
		line = strings.TrimSpace(verdictLine.ReplaceAllString(line, ""))
		line = strings.TrimLeft(line, "*#>-• ")
		if utf8.RuneCountInString(line) >= 8 {
			return line
		}
	}
	return ""
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Cut is s in at most n bytes, whole characters, with an ellipsis when it was longer.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
