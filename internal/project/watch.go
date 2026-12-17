package project

// Watching a team's or swarm's board while it runs (plan PR 26): every Watch, the office works out
// each role's lane from the board and its worker's events, the monitor nudges a worker that has gone
// quiet or stopped without handing off, and the narrator sums up the board for the lead.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
	"github.com/kritnambutt/agent-office/internal/board"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

type watcher struct {
	run  string
	mon  *board.Monitor
	nar  *board.Narrator
	stop chan struct{}
}

func (p *Project) now() time.Time {
	if p.o.Now != nil {
		return p.o.Now()
	}
	return time.Now()
}

// watchLocked starts watching the run's board, if it has one and isn't watched; p.mu is held.
func (p *Project) watchLocked() {
	run := p.run
	if run == nil || run.Status != "running" || p.board == nil || p.o.Seen == nil || (p.watch != nil && p.watch.run == run.Id) {
		return
	}
	if p.watch != nil {
		close(p.watch.stop)
	}
	w := &watcher{run: run.Id, stop: make(chan struct{})}
	w.mon = &board.Monitor{
		Board: p.board,
		Now:   p.now,
		Seen: func(agent string) (board.Seen, bool) {
			// Called from Look, with p.mu held.
			for _, r := range p.run.Roles {
				if r.Worker != nil && r.Worker.Name == agent {
					return p.o.Seen(r.Worker.Id)
				}
			}
			return board.Seen{}, false
		},
		Nudge: func(l board.Lane, text string) {
			for _, r := range p.run.Roles {
				if r.Worker != nil && r.Worker.Name == l.Agent && r.Report == nil {
					p.o.Workers.Prompt(r.Worker.Id, text, p.run.By)
				}
			}
		},
	}
	if p.o.Summarize != nil {
		goal := run.Goal
		w.nar = &board.Narrator{Board: p.board, Now: p.now, Summarize: func(ctx context.Context, posts []agyswarm.Post) (string, error) {
			return p.o.Summarize(ctx, goal, posts)
		}}
	}
	p.watch = w
	every := p.o.Watch
	if every == 0 {
		every = 30 * time.Second
	}
	if every < 0 {
		return
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				if !p.Look() {
					return
				}
			}
		}
	}()
}

// Look looks at the running board once: lanes, nudges and the narrator. It says whether there's
// still a board to watch.
func (p *Project) Look() bool {
	p.mu.Lock()
	w, run := p.watch, p.run
	if w == nil || run == nil || run.Id != w.run || run.Status != "running" {
		p.mu.Unlock()
		return false
	}
	lanes, nudged := w.mon.Check()
	changed := false
	for _, l := range lanes {
		for i := range run.Roles {
			r := &run.Roles[i]
			if r.Worker == nil || r.Worker.Name != l.Agent {
				continue
			}
			lane := protocol.ProjectLane(l.State)
			idle := float64(l.Idle.Milliseconds())
			if r.Lane == nil || *r.Lane != lane {
				changed = true
			}
			r.Lane, r.Idle = &lane, &idle
		}
	}
	for _, l := range nudged {
		what := "has been quiet for a while"
		if l.State == board.LaneStalled {
			what = "stopped without handing off"
		}
		p.toast(l.Agent+" "+what+": the office nudged them.", "info")
	}
	if stopped, spent := p.checkBudget(run); stopped {
		p.publish()
		p.mu.Unlock()
		return false
	} else if spent {
		changed = true
	}
	if changed {
		p.publish()
	}
	nar := w.nar
	p.mu.Unlock()
	if nar != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		_, _ = nar.Tick(ctx)
		cancel()
	}
	return true
}

// stopWatching stops the watch, if any; p.mu is held.
func (p *Project) stopWatching() {
	if p.watch != nil {
		close(p.watch.stop)
		p.watch = nil
	}
}

// NarratorNote is what a lead is told about the narrator's summaries.
const NarratorNote = " Posts by narrator sum up the board every few posts: read those rather than every post."

// SummarySystem is what the narrator's small model is told.
const SummarySystem = `You are the narrator of a team of coding agents working together on one goal. You get the goal and the posts on their shared board since your last summary. Write a short summary for the team's lead: who did what, what's done, what's blocked or disputed, and what's next. At most 6 short lines, plain text, no headings. Don't invent anything the posts don't say.`

// SummaryInput is the narrator's input: the goal and the posts.
func SummaryInput(goal string, posts []agyswarm.Post) string {
	var b strings.Builder
	b.WriteString("Goal: " + goal + "\n\nPosts:\n")
	for _, p := range posts {
		b.WriteString("#" + strconv.FormatInt(p.Seq, 10) + " " + p.Agent)
		if p.Kind != "" {
			b.WriteString(" [" + p.Kind + "]")
		}
		b.WriteString(": " + cutBytes(p.Text, 1500) + "\n")
	}
	return b.String()
}
