package board

// Lanes, the monitor and the narrator (plan PR 26). A lane is one worker's line on the board: what
// it's doing now, worked out from where it is on the board and from its worker's events. The
// monitor watches the lanes and nudges a worker that has gone quiet or stopped without handing
// off; the narrator sums the board up every few posts so a lead reads that instead of every post.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
)

// Lane states.
const (
	LaneWorking = "working"
	// LaneWaiting: in office-board wait, for someone to mention it.
	LaneWaiting = "waiting"
	// LaneNeedsYou: its CLI is asking a person something.
	LaneNeedsYou = "needs-you"
	// LaneQuiet: working, but no event for a long while: stuck, or a very long step.
	LaneQuiet = "quiet"
	// LaneStalled: its turn ended (or it exited) without handing off.
	LaneStalled = "stalled"
	LaneDone    = "done"
)

// Seen is what the office last saw of a worker: its status (protocol.WorkerStatus) and when it
// last did anything.
type Seen struct {
	Status string
	Last   time.Time
}

// Lane is one worker's line on the board.
type Lane struct {
	Agent string
	Role  string
	State string
	// Idle is how long since it last did anything.
	Idle time.Duration
	// Posts is how many posts it has made.
	Posts int
}

// Lanes are the board's workers' lanes, in the order they joined. seen tells what the office saw of
// each (false when it doesn't know). A worker is quiet after quiet with no event while working, and
// stalled after stalled with its turn over and no handoff.
func (b *Board) Lanes(seen func(agent string) (Seen, bool), now time.Time, quiet, stalled time.Duration) []Lane {
	b.mu.Lock()
	names := make([]string, 0, len(b.members.Members))
	for n := range b.members.Members {
		names = append(names, n)
	}
	type info struct {
		role, phase string
		waiting     bool
	}
	infos := map[string]info{}
	for _, n := range names {
		m := b.members.Members[n]
		infos[n] = info{m.Role, m.Phase, b.waiting[n] > 0}
	}
	posts := map[string]int{}
	first := map[string]int64{}
	_ = agyswarm.Scan(b.file(), func(p agyswarm.Post) bool {
		posts[p.Agent]++
		if _, ok := first[p.Agent]; !ok {
			first[p.Agent] = p.Seq
		}
		return true
	})
	b.mu.Unlock()
	// Joined order: the office's "joined" post names each, so sort by when each first appears.
	joined := func(n string) int64 {
		var at int64 = 1 << 62
		_ = agyswarm.Scan(b.file(), func(p agyswarm.Post) bool {
			if p.Agent == "office" && strings.HasPrefix(p.Text, n+" joined") {
				at = p.Seq
				return false
			}
			return true
		})
		return at
	}
	order := map[string]int64{}
	for _, n := range names {
		order[n] = joined(n)
	}
	slices.SortFunc(names, func(a, c string) int {
		if order[a] != order[c] {
			return int(order[a] - order[c])
		}
		return strings.Compare(a, c)
	})
	out := make([]Lane, 0, len(names))
	for _, n := range names {
		in := infos[n]
		l := Lane{Agent: n, Role: in.role, State: LaneWorking, Posts: posts[n]}
		s, ok := seen(n)
		if ok && !s.Last.IsZero() {
			l.Idle = max(0, now.Sub(s.Last))
		}
		switch {
		case in.phase == "DONE":
			l.State = LaneDone
		case in.waiting:
			l.State = LaneWaiting
		case !ok:
		case s.Status == "needs_input":
			l.State = LaneNeedsYou
		case s.Status == "exited" || s.Status == "offline":
			l.State = LaneStalled
		case s.Status == "idle" || s.Status == "done":
			if l.Idle >= stalled {
				l.State = LaneStalled
			}
		case l.Idle >= quiet:
			l.State = LaneQuiet
		}
		out = append(out, l)
	}
	return out
}

// Monitor watches a board's lanes and nudges a worker each time it goes quiet or stalls: a post on
// the board that mentions it, and Nudge, at most MaxNudges times a worker.
type Monitor struct {
	Board *Board
	Seen  func(agent string) (Seen, bool)
	// Nudge gets the worker going again (the office prompts it); it may be nil.
	Nudge func(l Lane, text string)
	Now   func() time.Time
	// Quiet and Stalled are how long before a lane is quiet or stalled (10 and 3 minutes when 0).
	Quiet, Stalled time.Duration
	MaxNudges      int

	flagged map[string]string
	nudges  map[string]int
}

// Check works out the lanes now and nudges whoever has newly gone quiet or stalled; it returns the
// lanes and the ones it nudged.
func (m *Monitor) Check() (lanes, nudged []Lane) {
	now := time.Now()
	if m.Now != nil {
		now = m.Now()
	}
	quiet, stalled := orDur(m.Quiet, 10*time.Minute), orDur(m.Stalled, 3*time.Minute)
	if m.flagged == nil {
		m.flagged, m.nudges = map[string]string{}, map[string]int{}
	}
	lanes = m.Board.Lanes(m.Seen, now, quiet, stalled)
	most := m.MaxNudges
	if most == 0 {
		most = 2
	}
	for _, l := range lanes {
		if l.State != LaneQuiet && l.State != LaneStalled {
			delete(m.flagged, l.Agent)
			continue
		}
		if m.flagged[l.Agent] == l.State || m.nudges[l.Agent] >= most {
			continue
		}
		m.flagged[l.Agent] = l.State
		m.nudges[l.Agent]++
		text := fmt.Sprintf("@%s you've been quiet for %s. Post where you are and what's next, or what's blocking you.", l.Agent, minutes(l.Idle))
		if l.State == LaneStalled {
			text = fmt.Sprintf("@%s your turn ended without a handoff. Finish your part and hand off with office-project, or post what's blocking you.", l.Agent)
		}
		_, _ = m.Board.Post("monitor", "control", text)
		if m.Nudge != nil {
			m.Nudge(l, strings.Replace(text, "@"+l.Agent+" y", "Y", 1))
		}
		nudged = append(nudged, l)
	}
	return lanes, nudged
}

// Narrator sums a board up every Every posts (8 when 0), or after MinGap (10 minutes when 0) once
// at least 3 have come in, as a "summary" post by narrator. Summarize writes the summary; the
// narrator's and the monitor's own posts don't count.
type Narrator struct {
	Board     *Board
	Summarize func(ctx context.Context, posts []agyswarm.Post) (string, error)
	Now       func() time.Time
	Every     int
	MinGap    time.Duration

	after int64
	at    time.Time
}

// Tick posts a summary when it's due; it says whether it did.
func (n *Narrator) Tick(ctx context.Context) (bool, error) {
	now := time.Now()
	if n.Now != nil {
		now = n.Now()
	}
	if n.at.IsZero() {
		n.at = now
	}
	var fresh []agyswarm.Post
	last := n.after
	for _, p := range n.Board.Read("narrator", n.after) {
		last = max(last, p.Seq)
		if p.Agent != "narrator" && p.Agent != "monitor" {
			fresh = append(fresh, p)
		}
	}
	every := n.Every
	if every == 0 {
		every = 8
	}
	if len(fresh) < every && (len(fresh) < 3 || now.Sub(n.at) < orDur(n.MinGap, 10*time.Minute)) {
		return false, nil
	}
	text, err := n.Summarize(ctx, fresh)
	if err != nil {
		return false, err
	}
	n.after, n.at = last, now
	if strings.TrimSpace(text) == "" {
		return false, nil
	}
	_, err = n.Board.Post("narrator", "summary", cutText(text))
	return err == nil, err
}

func cutText(s string) string {
	if len(s) <= MaxPost {
		return s
	}
	return s[:MaxPost]
}

func orDur(d, or time.Duration) time.Duration {
	if d == 0 {
		return or
	}
	return d
}

func minutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m == 1 {
		return "a minute"
	}
	return fmt.Sprintf("%d minutes", m)
}
