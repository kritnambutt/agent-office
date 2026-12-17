package office

// Workers whose work landed (src/server/leave-on-merge.ts, src/shared/status.ts's workerPr and what
// src/server/floor.ts does with them): a pull request of theirs merged and none is open. With
// ⚙️ Settings' "go home once merged" on, they go home by themselves once they're at rest and nobody
// has their terminal open, and their worktree goes unless it holds work that isn't on GitHub. A
// worker across repositories isn't ported: it never lands here.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/workers"
)

// How long after a pull request list or a worker's change the office looks for workers whose work landed.
const landedDelay = 1500 * time.Millisecond

func init() {
	handle(map[string]handler{"leaveOnMerge.set": leaveOnMergeSet})
}

// leaveOnMerge is whether a worker whose pull request merged goes home by itself, kept in
// leave-on-merge.json in the office's data. The same on every floor; off until someone turns it on.
type leaveOnMerge struct {
	path  string
	mu    sync.Mutex
	saved *protocol.LeaveOnMergeState
}

func openLeaveOnMerge(dataDir string) *leaveOnMerge {
	l := &leaveOnMerge{path: filepath.Join(dataDir, "leave-on-merge.json")}
	raw, err := os.ReadFile(l.path)
	if err != nil {
		// Never set: workers wait to be sent home.
		return l
	}
	var s map[string]any
	if json.Unmarshal(raw, &s) != nil {
		return l
	}
	on, ok := s["on"].(bool)
	if !ok {
		return l
	}
	by, isText := s["by"].(string)
	if !isText {
		by = "someone"
	}
	at, isNum := s["at"].(float64)
	if !isNum {
		at = 0
	}
	l.saved = &protocol.LeaveOnMergeState{On: on, By: &by, At: &at}
	return l
}

func (l *leaveOnMerge) On() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.saved != nil && l.saved.On
}

func (l *leaveOnMerge) State() protocol.LeaveOnMergeState {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.saved == nil {
		return protocol.LeaveOnMergeState{}
	}
	return *l.saved
}

func (l *leaveOnMerge) Set(on bool, by string) protocol.LeaveOnMergeState {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := float64(time.Now().UnixMilli())
	l.saved = &protocol.LeaveOnMergeState{On: on, By: &by, At: &at}
	if raw, err := json.MarshalIndent(l.saved, "", "  "); err == nil {
		// Disk trouble shouldn't take the office down.
		_ = os.WriteFile(l.path, raw, 0o600)
	}
	return *l.saved
}

func leaveOnMergeSet(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	on := msg["on"] == true
	if on == o.leaveOnMerge.On() {
		return
	}
	o.broadcast(protocol.LeaveOnMergeMsg{T: "leaveOnMerge", State: o.leaveOnMerge.Set(on, who)}, "", false)
	if on {
		o.toastAll("🏠 "+who+" set workers to go home by themselves once their pull request merges", "info")
		// The ones already merged go now.
		for _, f := range o.floors {
			o.sendLandedHome(f)
		}
	} else {
		o.toastAll("🪑 "+who+" set workers whose pull request merged to stay until they're sent home", "info")
	}
}

// workerPr is a worker's pull request: one still open wins, else one that merged (the purple bubble).
// It's its own when it's the one it was given or opened, one it opened before, its queue task's, or
// the one from its worktree's branch.
func workerPr(w protocol.WorkerInfo, pulls []protocol.GhPull, tasks []protocol.QueueTask) (state string, number int, ok bool) {
	mine := map[float64]bool{}
	if w.Pr != nil {
		mine[w.Pr.Number] = true
	}
	for _, n := range w.PastPrs {
		mine[n] = true
	}
	for _, t := range tasks {
		if t.WorkerId != nil && *t.WorkerId == w.Id && t.Pr != nil {
			mine[t.Pr.Number] = true
		}
	}
	type seen struct {
		number float64
		state  string
	}
	var list []seen
	for _, p := range pulls {
		if mine[p.Number] || (w.Worktree != nil && w.Worktree.Branch == p.HeadRefName) {
			list = append(list, seen{p.Number, p.State})
		}
	}
	has := func(n float64) bool { return slices.ContainsFunc(list, func(s seen) bool { return s.number == n }) }
	// Its task's pull request can drop off the list GitHub sends (the last 30 merged): keep what the queue saw.
	for _, t := range tasks {
		if t.WorkerId != nil && *t.WorkerId == w.Id && t.Pr != nil && !has(t.Pr.Number) {
			list = append(list, seen{t.Pr.Number, t.Pr.State})
		}
	}
	// Opened from its desk but not on the list yet (still loading, or no gh to ask): it's open.
	if w.Pr != nil && !has(w.Pr.Number) {
		list = append(list, seen{w.Pr.Number, "OPEN"})
	}
	for _, s := range list {
		if s.state == "OPEN" || s.state == "DRAFT" {
			return "open", int(s.number), true
		}
	}
	for _, s := range list {
		if s.state == "MERGED" {
			return "merged", int(s.number), true
		}
	}
	return "", 0, false
}

// landedWork is a worker's work, landed: a pull request of its merged and none is open, with the
// head of what merged (when GitHub said), whatever the worker is doing now.
func landedWork(w protocol.WorkerInfo, pulls []protocol.GhPull, tasks []protocol.QueueTask) (pr int, head string, ok bool) {
	if len(w.Repos) > 0 {
		return 0, "", false
	}
	state, n, has := workerPr(w, pulls, tasks)
	if !has || state != "merged" {
		return 0, "", false
	}
	for _, p := range pulls {
		if int(p.Number) == n && p.HeadRefOid != nil {
			head = *p.HeadRefOid
			break
		}
	}
	return n, head, true
}

// notLeaving is why a worker whose work landed doesn't go home by itself yet, in a few words; ""
// when nothing keeps it. Board agents, shells and the meeting table don't come and go by pull request.
func notLeaving(w protocol.WorkerInfo) string {
	if seat, ok := workers.SeatByID(w.DeskId); w.Kind != "agent" {
		return "a shell"
	} else if w.Meeting != nil {
		return "at the meeting table"
	} else if ok && seat.Station != "" {
		return "a board agent"
	}
	switch w.Status {
	case "needs_input":
		return "waiting on someone"
	case "starting", "working":
		return "still working"
	}
	if w.PrOpening != nil && *w.PrOpening {
		return "opening a pull request"
	}
	if len(w.Viewers) > 0 {
		verb := " have"
		if len(w.Viewers) == 1 {
			verb = " has"
		}
		return strings.Join(w.Viewers, ", ") + verb + " its terminal open"
	}
	return ""
}

// landed is whether a worker's work landed on its floor, and the merged head that's delivered.
func (f *Floor) landed(w protocol.WorkerInfo) (pr int, head string, ok bool) {
	return landedWork(w, f.github.Pulls().Items, f.queue.State().Tasks)
}

// sendLandedHome, with "go home once merged" on, sends home every worker on f whose pull request
// merged, once it's at rest and nobody has its terminal open. Called whenever that might have
// changed; it looks a moment later, once for a burst of calls. o.mu is held.
func (o *Office) sendLandedHome(f *Floor) {
	if f.landedTimer != nil || !o.leaveOnMerge.On() {
		return
	}
	f.landedTimer = time.AfterFunc(landedDelay, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		f.landedTimer = nil
		if !o.leaveOnMerge.On() || !slices.Contains(o.floors, f) {
			return
		}
		pulls, tasks := f.github.Pulls().Items, f.queue.State().Tasks
		for _, w := range f.workers.List() {
			if notLeaving(w) != "" {
				continue
			}
			pr, head, ok := landedWork(w, pulls, tasks)
			if !ok {
				continue
			}
			gone, still := f.workers.Kill(w.Id)
			if !still {
				continue
			}
			o.toastFloor(f, "🏠 "+w.Name+" went home: PR #"+strconv.Itoa(pr)+" merged", "info")
			o.afterHome(f, gone, "", head)
		}
	})
}

// stopLanding stops a look that's due; o.mu is held.
func (f *Floor) stopLanding() {
	if f.landedTimer != nil {
		f.landedTimer.Stop()
		f.landedTimer = nil
	}
}
