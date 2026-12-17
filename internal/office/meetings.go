package office

// The meeting room (internal/meetings): calling a meeting, stopping it, and clearing the table
// (src/server/ws/handlers/meetings.ts).

import (
	"errors"
	"math"
	"slices"

	"github.com/kritnambutt/agent-office/internal/meetings"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/workers"
)

func init() {
	handle(map[string]handler{
		"meeting.start": meetingStart,
		"meeting.stop": func(o *Office, c *Client, _ Msg) {
			if f := o.here(c); f != nil {
				o.warn(c, f.meetings.Stop(c.peer.Name))
			}
		},
		"meeting.clear": func(o *Office, c *Client, _ Msg) {
			if f := o.here(c); f != nil {
				o.warn(c, f.meetings.Clear(c.peer.Name))
			}
		},
	})
}

// seatWorkers is the floor's workers as the meeting room needs them.
type seatWorkers struct{ *workers.Manager }

func (w seatWorkers) Seat(deskID, by, prompt, provider string, model *string, effort protocol.AgentEffort, meeting string, wt *protocol.MeetingWorktree, owner string) (protocol.WorkerInfo, string) {
	return w.Spawn(workers.Hire{DeskID: deskID, By: by, Prompt: prompt, Kind: "agent", Provider: provider, Model: model, Effort: effort, Owner: owner, Meeting: meeting, MeetingTree: wt})
}

func (w seatWorkers) Kill(id string) { w.Manager.Kill(id) }

func (o *Office) openMeetings(f *Floor) {
	var trees meetings.Trees
	if f.project.Branch != nil {
		trees = f.workers.Trees()
	}
	f.meetings = meetings.Open(f.dir, f.def.dataDir(), seatWorkers{f.workers}, trees, meetings.Events{
		Update: func(state protocol.MeetingState) {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.toFloor(f, protocol.MeetingMsg{T: "meeting", State: state}, false)
		},
		Toast: func(text, level string) {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.toastFloor(f, text, level)
		},
		HiringPaused: func() string { return o.ledger.HiringPaused() },
		PostReview: func(pr int, file, owner string) (string, error) {
			o.mu.Lock()
			as, why := o.ghAs(owner)
			o.mu.Unlock()
			if why != "" {
				return "", errors.New(why)
			}
			return f.github.Review(pr, file, as)
		},
		Prompt: o.prompts.Text,
	})
}

// whole is a count a message gives: a whole number over 0, else 0.
func whole(v any) int {
	n, ok := v.(float64)
	if !ok || n <= 0 || n != math.Trunc(n) || n > math.MaxInt32 {
		return 0
	}
	return int(n)
}

func meetingStart(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	req := meetings.Request{
		Pattern: protocol.MeetingPattern(str(msg["pattern"], 32)), Prompt: str(msg["prompt"], 20000),
		Title: str(msg["title"], 200), Output: str(msg["output"], 300),
		PR: whole(msg["pr"]), Issue: whole(msg["issue"]), Rounds: whole(msg["rounds"]),
	}
	if p, has := msg["provider"]; has && p != nil {
		s, _ := p.(string)
		if !slices.Contains(f.project.AgentProviders, protocol.AgentProvider(s)) {
			o.warn(c, "Unknown agent provider")
			return
		}
		req.Provider = &s
	}
	roles := asList(msg["roles"])
	for _, r := range roles[:min(len(roles), 8)] {
		req.Roles = append(req.Roles, str(r, 80))
	}
	parts := asList(msg["parts"])
	for _, p := range parts[:min(len(parts), 200)] {
		req.Parts = append(req.Parts, str(p, 500))
	}
	if m, has := msg["model"]; has && m != nil {
		s := str(m, 257) // OPEN_CODE_MODEL_MAX + 1
		req.Model = &s
	}
	if e, ok := msg["effort"].(string); ok && slices.Contains(efforts, e) {
		eff := protocol.AgentEffort(e)
		req.Effort = &eff
	}
	provider := string(f.workers.OfficeDefault().Provider)
	if req.Provider != nil {
		provider = *req.Provider
	}
	o.withSignIn(c, claudeFor(provider), func() {
		o.withFreshBase(c, f, func() { o.warn(c, f.meetings.Start(req, who, c.accountID)) })
	}, nil)
}
