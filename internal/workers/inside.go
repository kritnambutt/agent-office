package workers

import (
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// What goes on inside a worker's session, for the office to show: the subagents it spawns (a swarm
// is many of them), and a short feed of its tool calls and the hooks that ran.
// Each provider's hooks report what they tell. The feed lives in memory; after a restart it's
// rebuilt from the end of the worker's event log (feedFromLog).

const (
	// maxSubagents is how many subagents a worker shows at once (the oldest finished go first),
	// and maxFeed how long its feed is.
	maxSubagents = 24
	maxFeed      = 14
	// lingerMs: a finished subagent stays this long, so it's seen leaving.
	lingerMs = 20_000
)

// askedSub is a subagent its parent asked for that hasn't started yet: its type, and what it was
// sent to do.
type askedSub struct{ typ, task string }

// inside is what a worker's handle keeps of its session's insides beyond its info.
type inside struct {
	asked []askedSub
}

// noteInside puts one more line on its feed.
func noteInside(info *protocol.WorkerInfo, kind, text string, now float64, agent string, ok *bool) {
	ev := protocol.InsideEvent{At: now, Kind: kind, Text: truncate(text, 80), Ok: ok}
	if agent != "" {
		ev.Agent = &agent
	}
	info.Feed = append(info.Feed, ev)
	if len(info.Feed) > maxFeed {
		info.Feed = slices.Clone(info.Feed[len(info.Feed)-maxFeed:])
	}
}

// prune lets finished subagents that have lingered long enough go, and the oldest finished ones
// when there are too many.
func prune(info *protocol.WorkerInfo, now float64) {
	var subs []protocol.SubAgent
	for _, s := range info.Subagents {
		ended := now
		if s.EndedAt != nil {
			ended = *s.EndedAt
		}
		if s.Status == "working" || now-ended < lingerMs {
			subs = append(subs, s)
		}
	}
	for len(subs) > maxSubagents {
		i := slices.IndexFunc(subs, func(s protocol.SubAgent) bool { return s.Status == "done" })
		if i < 0 {
			i = 0
		}
		subs = slices.Delete(subs, i, i+1)
	}
	info.Subagents = subs
}

// subagentAsked: its session asked for a subagent of typ to do task (the tool call that spawns
// one), before that one has an id.
func (in *inside) subagentAsked(typ, task string) {
	in.asked = append(in.asked, askedSub{typ, truncate(task, 80)})
	if len(in.asked) > maxSubagents {
		in.asked = in.asked[len(in.asked)-maxSubagents:]
	}
}

// subagentStarted: a subagent started. Its task is task, or what its parent asked one of its type
// for (the oldest asked for, when the type says nothing). It's where it is in info.Subagents.
func (in *inside) subagentStarted(info *protocol.WorkerInfo, id, typ, task string, now float64) int {
	if i := slices.IndexFunc(info.Subagents, func(s protocol.SubAgent) bool { return s.Id == id }); i >= 0 {
		return i
	}
	var mine *askedSub
	i := slices.IndexFunc(in.asked, func(a askedSub) bool { return a.typ == typ })
	if i < 0 && len(in.asked) > 0 {
		i = 0
	}
	if i >= 0 {
		a := in.asked[i]
		mine = &a
		in.asked = slices.Delete(in.asked, i, i+1)
	}
	name := typ
	if name == "" && mine != nil {
		name = mine.typ
	}
	if name == "" {
		name = "agent"
	}
	sub := protocol.SubAgent{Id: id, Type: truncate(name, 40), Status: "working", StartedAt: now}
	if task != "" {
		t := truncate(task, 80)
		sub.Task = &t
	} else if mine != nil {
		t := mine.task
		sub.Task = &t
	}
	info.Subagents = append(info.Subagents, sub)
	text := "▶ " + sub.Type
	if sub.Task != nil && *sub.Task != "" {
		text += ": " + *sub.Task
	}
	noteInside(info, "agent", text, now, id, nil)
	prune(info, now)
	return slices.IndexFunc(info.Subagents, func(s protocol.SubAgent) bool { return s.Id == id })
}

// subagentTool: a tool call a subagent made (one the office hasn't seen start is taken on here).
func (in *inside) subagentTool(info *protocol.WorkerInfo, id, typ, tool string, now float64) {
	a := truncate(tool, 80)
	// One pruned the moment it came has nothing left to show but the line on the feed.
	if i := in.subagentStarted(info, id, typ, "", now); i >= 0 {
		sub := &info.Subagents[i]
		sub.Status = "working"
		sub.EndedAt = nil
		sub.Activity = &a
		sub.Tools++
	}
	noteInside(info, "tool", a, now, id, nil)
}

// subagentStopped: a subagent finished.
func subagentStopped(info *protocol.WorkerInfo, id string, now float64) {
	i := slices.IndexFunc(info.Subagents, func(s protocol.SubAgent) bool { return s.Id == id })
	if i < 0 || info.Subagents[i].Status == "done" {
		return
	}
	sub := &info.Subagents[i]
	sub.Status = "done"
	end := now
	sub.EndedAt = &end
	text := "■ " + sub.Type + " done"
	if sub.Tools > 0 {
		text += " (" + itoa(int(sub.Tools)) + " tool calls)"
	}
	noteInside(info, "agent", text, now, id, nil)
	prune(info, now)
}

// clearInside: its process ended, or a new conversation started: nobody is working inside it any more.
func (in *inside) clear(info *protocol.WorkerInfo) {
	in.asked = nil
	info.Subagents = nil
}

// jsTrim is JavaScript's trim().
func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

// isJSSpace is what \s and trim() take for white space in JavaScript.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}
