package office

// The pull request loop (internal/prloop): when GitHub says a worker's open pull request has failing
// checks, a request for changes or a merge conflict, the problem goes back to that worker as a
// prompt, once per problem and commit and at most prloop.MaxRounds times, then a person is asked.
// It looks whenever the pull request board or a worker changes, and only at workers at rest.

import (
	"strconv"
	"sync"

	"github.com/kritnambutt/agent-office/internal/prloop"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// floorLoops is each floor's prloop.Store, by its data directory.
var floorLoops sync.Map

func loopOf(f *Floor) *prloop.Store {
	dir := f.def.dataDir()
	s, ok := floorLoops.Load(dir)
	if !ok {
		s, _ = floorLoops.LoadOrStore(dir, prloop.Open(dir))
	}
	return s.(*prloop.Store)
}

// prOf is what the loop reads off a pull request on the board.
func prOf(p protocol.GhPull) prloop.PR {
	pr := prloop.PR{Number: int(p.Number), Base: p.BaseRefName, Checks: p.Checks, Review: p.ReviewDecision}
	if p.HeadRefOid != nil {
		pr.Head = *p.HeadRefOid
	}
	if p.Mergeable != nil {
		pr.Mergeable = *p.Mergeable
	}
	return pr
}

// loopBusy is whether a worker is mid-turn or waiting on someone, so a prompt would land on top.
func loopBusy(w protocol.WorkerInfo) bool {
	switch w.Status {
	case "starting", "working", "needs_input":
		return true
	}
	return w.PrOpening != nil && *w.PrOpening
}

// loopPulls sends each problem on f's open pull requests back to the worker that owns it. o.mu is
// held; the prompts go out after it's let go.
func (o *Office) loopPulls(f *Floor) {
	pulls := f.github.Pulls()
	if pulls.Loading || pulls.Error != nil || len(pulls.Items) == 0 {
		return
	}
	store := loopOf(f)
	byNumber := map[int]protocol.GhPull{}
	var done []int
	for _, p := range pulls.Items {
		byNumber[int(p.Number)] = p
		if p.State == "MERGED" || p.State == "CLOSED" {
			done = append(done, int(p.Number))
		}
	}
	store.Forget(done)
	tasks := f.queue.State().Tasks
	type send struct{ id, name, text string }
	var sends []send
	for _, w := range f.workers.List() {
		if w.Kind != "agent" || len(w.Repos) > 0 {
			continue
		}
		state, n, ok := workerPr(w, pulls.Items, tasks)
		p, listed := byNumber[n]
		if !ok || state != "open" || !listed || p.State != "OPEN" {
			continue
		}
		pr := prOf(p)
		rec := store.Get(n)
		if rec.Prune(pr) {
			store.Put(n, rec)
		}
		d, ok := prloop.Next(pr, rec, loopBusy(w))
		if !ok {
			continue
		}
		rec.Apply(d, w.Id)
		store.Put(n, rec)
		num := strconv.Itoa(n)
		if d.GiveUp {
			o.toastFloor(f, "🙋 PR #"+num+" still has "+prloop.Why(d.Kind)+" after "+strconv.Itoa(prloop.MaxRounds)+" rounds with "+w.Name+": it needs a person", "warn")
			continue
		}
		o.toastFloor(f, "🔁 Sent "+prloop.Why(d.Kind)+" on PR #"+num+" back to "+w.Name+" (round "+strconv.Itoa(d.Round)+" of "+strconv.Itoa(prloop.MaxRounds)+")", "info")
		sends = append(sends, send{w.Id, w.Name, prloop.Message(d, pr)})
	}
	if len(sends) > 0 {
		go func() {
			for _, s := range sends {
				if why := f.workers.Prompt(s.id, s.text, "pull request loop"); why != "" {
					o.mu.Lock()
					o.toastFloor(f, "Couldn't send PR feedback to "+s.name+": "+why, "warn")
					o.mu.Unlock()
				}
			}
		}()
	}
}
