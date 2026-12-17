package meetings

// The meeting room's patterns (src/shared/meetings.ts): how 2–5 workers at the table work on one
// question or task together.

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

type pattern struct {
	icon, label string
	roles       []string
	seats       [3]int // min, max, default
	rounds      [3]int
	output      func(slug string, pr int) string
	needs       string // "pr", "parts" or ""
}

var patterns = map[protocol.MeetingPattern]pattern{
	"debate": {icon: "🗣️", label: "Debate", roles: []string{"Chair", "Pragmatist", "Skeptic", "Simplifier", "User advocate"},
		seats: [3]int{2, 5, 3}, rounds: [3]int{2, 4, 3}, output: func(slug string, _ int) string { return "docs/decisions/" + slug + ".md" }},
	"lead": {icon: "🧭", label: "Lead & team", roles: []string{"Lead", "Engineer", "Engineer", "Engineer", "Engineer"},
		seats: [3]int{2, 5, 3}, rounds: [3]int{3, 3, 3}, output: func(slug string, _ int) string { return "docs/meetings/" + slug + ".md" }},
	"mapreduce": {icon: "🗂️", label: "Map-reduce", roles: []string{"Reducer", "Mapper", "Mapper", "Mapper", "Mapper"},
		seats: [3]int{2, 5, 3}, rounds: [3]int{2, 2, 2}, output: func(slug string, _ int) string { return "docs/meetings/" + slug + ".md" }, needs: "parts"},
	"redblue": {icon: "🛡️", label: "Red / blue", roles: []string{"Blue team", "Red team"},
		seats: [3]int{2, 2, 2}, rounds: [3]int{1, 5, 3}, output: func(slug string, _ int) string { return "docs/reviews/" + slug + ".md" }},
	"review": {icon: "🔍", label: "Review panel", roles: []string{"Correctness", "Security", "Performance & simplicity", "Tests", "API design"},
		seats: [3]int{2, 5, 3}, rounds: [3]int{2, 2, 2}, output: func(_ string, pr int) string {
			if pr == 0 {
				return "reviews/pr-n.md"
			}
			return fmt.Sprintf("reviews/pr-%d.md", pr)
		}, needs: "pr"},
}

// NotesDir is the round notes' folder at the top of a meeting's worktree.
const NotesDir = ".meeting"

var (
	slugJunk  = regexp.MustCompile(`[^a-z0-9]+`)
	slugEnds  = regexp.MustCompile(`^-+|-+$`)
	slugTail  = regexp.MustCompile(`-+$`)
	absolute  = regexp.MustCompile(`^[/\\]|^[a-zA-Z]:`)
	pathSplit = regexp.MustCompile(`[/\\]`)
	controls  = regexp.MustCompile(`[\x00-\x1f]`)
)

// Slugify is a title as a file or branch name: "Pick a cache!" → "pick-a-cache".
func Slugify(s string, max int) string {
	t := slugEnds.ReplaceAllString(slugJunk.ReplaceAllString(norm.NFKD.String(strings.ToLower(s)), "-"), "")
	t = slugTail.ReplaceAllString(cut(t, max), "")
	if t == "" {
		return "meeting"
	}
	return t
}

// OutputProblem says why an output path can't be used, or "" when it's fine.
func OutputProblem(p string) string {
	switch {
	case strings.TrimSpace(p) == "":
		return "Say which file the meeting writes"
	case len([]rune(p)) > 200:
		return "That output path is too long"
	case absolute.MatchString(p):
		return "The output file goes inside the project: give a path relative to it"
	}
	parts := pathSplit.Split(p, -1)
	for _, x := range parts {
		if x == ".." || x == "." || x == "" {
			return "The output path can’t have empty, . or .. parts"
		}
	}
	if parts[0] == ".git" || parts[0] == ".agent-office" || parts[0] == NotesDir {
		return "The output can’t go in " + parts[0] + "/"
	}
	if controls.MatchString(p) {
		return "The output path has control characters in it"
	}
	return ""
}

func roundsWord(n int) string {
	if n == 1 {
		return "1 round"
	}
	return fmt.Sprintf("%d rounds", n)
}

// fmtTokens is e.g. 950, 12k, 1.25M.
func fmtTokens(n float64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 10_000:
		return fixed(n/1000, 1) + "k"
	case n < 1e6:
		return fixed(n/1000, 0) + "k"
	case n < 10e6:
		return fixed(n/1e6, 2) + "M"
	}
	return fixed(n/1e6, 1) + "M"
}

// fixed is JavaScript's toFixed: halves round up, not to even.
func fixed(v float64, digits int) string {
	p := math.Pow(10, float64(digits))
	return strconv.FormatFloat(math.Round(v*p)/p, 'f', digits, 64)
}

func fmtCost(usd float64) string {
	if usd > 0 && usd < 0.005 {
		return "<$0.01"
	}
	s := fixed(usd, 2)
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return "$" + b.String() + "." + frac
}

func spend(m *protocol.Meeting) string {
	out := fmtTokens(m.Tokens) + " tokens"
	if m.CostKnown {
		out += " · " + fmtCost(m.Cost)
	} else if m.Cost > 0 {
		out += " · " + fmtCost(m.Cost) + "+"
	}
	return out
}

// Summary is the line on the room's door once a meeting is over.
func Summary(m *protocol.Meeting) string {
	p := patterns[m.Pattern]
	var ran string
	switch m.Status {
	case "done":
		ran = roundsWord(int(m.Round))
	case "stopped":
		ran = fmt.Sprintf("in round %v of %v", m.Round, m.Rounds)
	default:
		ran = fmt.Sprintf("round %v of %v", m.Round, m.Rounds)
	}
	head := p.icon + " " + p.label + " · " + ran + " · " + spend(m)
	if m.Status == "stopped" {
		reason := "stopped"
		if m.Reason != nil {
			reason = *m.Reason
		}
		return head + " · ⛔ " + reason
	}
	if m.Status == "running" {
		return head
	}
	where := ""
	switch {
	case m.Review != nil && m.Review.Url != nil && *m.Review.Url != "":
		where = " · posted on the PR"
	case m.Review != nil && m.Review.Error != nil && *m.Review.Error != "":
		where = " · couldn't post it: " + *m.Review.Error
	case m.Commit != nil && *m.Commit != "":
		where = " on " + m.Worktree.Branch
	case m.Worktree != nil:
		where = " in " + m.Worktree.Branch + "'s worktree"
	}
	return head + " · ✅ " + m.Output + where
}

func record(m *protocol.Meeting, now float64) protocol.MeetingRecord {
	r := protocol.MeetingRecord{Id: m.Id, Pattern: m.Pattern, Title: m.Title, Status: m.Status, Summary: Summary(m), CalledBy: m.CalledBy, FinishedAt: now, Output: m.Output}
	if m.FinishedAt != nil {
		r.FinishedAt = *m.FinishedAt
	}
	if m.Worktree != nil {
		b := m.Worktree.Branch
		r.Branch = &b
	}
	return r
}

// cut is s cut to n UTF-16 units, as JavaScript's slice would.
func cut(s string, n int) string {
	u := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if u+w > n {
			return s[:i]
		}
		u += w
	}
	return s
}
