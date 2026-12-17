// Package agentstats folds a worker's event log (internal/events) into what the replay page's 🧠
// Agents tab shows: what it's on now (its latest prompts, the tools it has running, how big its
// context was at its last model call), its tokens over time, the tools it used and how they went,
// and its turns. Everything comes from the log, so it's there after a restart and for workers long
// gone home, and a floor's workers can be set side by side to see where the tokens and failures go.
package agentstats

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kritnambutt/agent-office/internal/events"
)

const (
	// MaxPrompts and MaxCalls are how many of its latest prompts and tool calls a profile keeps.
	MaxPrompts = 8
	MaxCalls   = 30
	// MaxPoints is the most points its token history has; a longer log is bucketed down to it.
	MaxPoints = 120
	// cutText and cutArgs are how much of a prompt and of a call's arguments it keeps, in bytes.
	cutText = 600
	cutArgs = 160
)

// Prompt is one prompt it was given, by someone in the office or taken by its CLI.
type Prompt struct {
	At   int64  `json:"at"`
	By   string `json:"by,omitempty"`
	Text string `json:"text"`
}

// Call is one tool call: how it went and how long it took (0 while it's running).
type Call struct {
	At    int64  `json:"at"`
	Tool  string `json:"tool"`
	Args  string `json:"args,omitempty"`
	OK    *bool  `json:"ok,omitempty"`
	Ms    int64  `json:"ms,omitempty"`
	Agent string `json:"agent,omitempty"`
}

// Tool is what one tool came to over the log.
type Tool struct {
	Name    string `json:"name"`
	Calls   int    `json:"calls"`
	Fails   int    `json:"fails"`
	TotalMs int64  `json:"totalMs"`
	MaxMs   int64  `json:"maxMs"`
}

// Point is its tokens and cost up to At, summed from the start of the log.
type Point struct {
	At     int64   `json:"at"`
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	Cache  float64 `json:"cache"`
	Cost   float64 `json:"cost"`
}

// Turns is how its turns went.
type Turns struct {
	Done        int   `json:"done"`
	Failed      int   `json:"failed"`
	Interrupted int   `json:"interrupted"`
	TotalMs     int64 `json:"totalMs"`
}

// Profile is one worker, as its log tells it.
type Profile struct {
	Worker   string   `json:"worker"`
	Name     string   `json:"name,omitempty"`
	Provider string   `json:"provider,omitempty"`
	Models   []string `json:"models,omitempty"`
	First    int64    `json:"first,omitempty"`
	Last     int64    `json:"last,omitempty"`
	Events   int      `json:"events"`
	// Doing is its latest event, in a few words; Running the tools it has started and not finished.
	Doing   string   `json:"doing,omitempty"`
	Running []string `json:"running"`
	Prompts []Prompt `json:"prompts"`
	// Context is about how many tokens its last model call read (input and cache, over its calls),
	// when its CLI reports usage per call; 0 when it can't be told.
	Context  float64        `json:"context"`
	Compacts []int64        `json:"compacts"`
	Sessions int            `json:"sessions"`
	Total    events.Tally   `json:"total"`
	History  []Point        `json:"history"`
	Tools    []Tool         `json:"tools"`
	Calls    []Call         `json:"calls"`
	Turns    Turns          `json:"turns"`
	Agents   map[string]int `json:"agents"`
	Denied   int            `json:"denied"`
	Asked    int            `json:"asked"`
}

// Fold reads a worker's events, oldest first, into its profile.
func Fold(worker string, evs []events.Event) Profile {
	p := Profile{Worker: worker, Running: []string{}, Prompts: []Prompt{}, Compacts: []int64{}, History: []Point{}, Tools: []Tool{}, Calls: []Call{}, Agents: map[string]int{}}
	tools := map[string]*Tool{}
	open := map[string]int{} // call id → its index in calls
	var calls []Call
	var turnFrom int64
	var run Point
	for _, e := range evs {
		p.Events++
		if p.First == 0 {
			p.First = e.At
		}
		p.Last = max(p.Last, e.At)
		if e.Provider != "" && p.Provider == "" {
			p.Provider = e.Provider
		}
		if e.Model != "" && !slices.Contains(p.Models, e.Model) {
			p.Models = append(p.Models, e.Model)
		}
		switch e.Kind {
		case events.Hire:
			p.Name = e.Name
			if e.Text != "" {
				p.Prompts = keep(p.Prompts, Prompt{At: e.At, By: e.By, Text: cut(e.Text, cutText)})
			}
		case events.Ask, events.Prompt:
			if e.Text != "" && !repeat(p.Prompts, e.Text) {
				p.Prompts = keep(p.Prompts, Prompt{At: e.At, By: e.By, Text: cut(e.Text, cutText)})
			}
			if e.Kind == events.Prompt && turnFrom == 0 {
				turnFrom = e.At
			}
		case events.SessionStart:
			p.Sessions++
		case events.Compact:
			p.Compacts = append(p.Compacts, e.At)
		case events.ToolStart:
			t := tool(tools, e.Tool)
			t.Calls++
			calls = append(calls, Call{At: e.At, Tool: e.Tool, Args: args(e.Args), Agent: e.AgentType})
			if e.Call != "" {
				open[e.Call] = len(calls) - 1
			}
		case events.ToolEnd:
			i, started := open[e.Call]
			if !started || e.Call == "" {
				// Its start isn't in the log (or the CLI gives no ids): count it as one call.
				t := tool(tools, e.Tool)
				t.Calls++
				calls = append(calls, Call{At: e.At, Tool: e.Tool, Args: args(e.Args), Agent: e.AgentType})
				i = len(calls) - 1
			}
			delete(open, e.Call)
			c := &calls[i]
			ok := e.OK == nil || *e.OK
			c.OK = &ok
			c.Ms = max(0, e.At-c.At)
			t := tool(tools, c.Tool)
			t.TotalMs += c.Ms
			t.MaxMs = max(t.MaxMs, c.Ms)
			if !ok {
				t.Fails++
			}
		case events.TurnEnd, events.TurnFail, events.Interrupt:
			switch e.Kind {
			case events.TurnEnd:
				p.Turns.Done++
			case events.TurnFail:
				p.Turns.Failed++
			default:
				p.Turns.Interrupted++
			}
			if turnFrom > 0 {
				p.Turns.TotalMs += max(0, e.At-turnFrom)
			}
			turnFrom = 0
			// Whatever it had running is over with the turn.
			clear(open)
		case events.SubagentStart:
			p.Agents[cmp.Or(e.AgentType, "agent")]++
		case events.Guard:
			switch e.Status {
			case "deny":
				p.Denied++
			case "ask":
				p.Asked++
			}
		case events.Usage:
			if u := e.Usage; u != nil {
				p.Total.Add(events.Tally{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Cost: u.Cost, Calls: u.Calls})
				run = Point{At: e.At, Input: p.Total.Input, Output: p.Total.Output, Cache: p.Total.CacheRead + p.Total.CacheWrite, Cost: p.Total.Cost}
				p.History = append(p.History, run)
				if read := u.Input + u.CacheRead + u.CacheWrite; read > 0 && u.Calls > 0 {
					p.Context = read / u.Calls
				}
			}
		case events.Exit, events.Home:
			clear(open)
		}
		if d := doing(e); d != "" {
			p.Doing = d
		}
	}
	for _, i := range open {
		p.Running = append(p.Running, calls[i].Tool)
	}
	slices.Sort(p.Running)
	p.History = thin(p.History)
	for _, t := range tools {
		p.Tools = append(p.Tools, *t)
	}
	slices.SortFunc(p.Tools, func(a, b Tool) int { return cmp.Or(cmp.Compare(b.Calls, a.Calls), strings.Compare(a.Name, b.Name)) })
	if len(calls) > MaxCalls {
		calls = calls[len(calls)-MaxCalls:]
	}
	p.Calls = append(p.Calls, calls...)
	return p
}

func tool(tools map[string]*Tool, name string) *Tool {
	name = cmp.Or(name, "?")
	t := tools[name]
	if t == nil {
		t = &Tool{Name: name}
		tools[name] = t
	}
	return t
}

// keep adds a prompt, keeping the latest MaxPrompts.
func keep(ps []Prompt, p Prompt) []Prompt {
	ps = append(ps, p)
	if len(ps) > MaxPrompts {
		ps = ps[len(ps)-MaxPrompts:]
	}
	return ps
}

// repeat: the same text was the latest prompt (an office prompt its CLI then took).
func repeat(ps []Prompt, text string) bool {
	return len(ps) > 0 && strings.TrimSpace(ps[len(ps)-1].Text) == strings.TrimSpace(cut(text, cutText))
}

// doing is an event in a few words, "" for one that says nothing about what it's on.
func doing(e events.Event) string {
	switch e.Kind {
	case events.ToolStart:
		return "Running " + cmp.Or(e.Tool, "a tool")
	case events.ToolEnd:
		return "Ran " + cmp.Or(e.Tool, "a tool")
	case events.Prompt, events.Ask:
		return "Working on a prompt"
	case events.Permission:
		return "Waiting for permission"
	case events.TurnEnd:
		return "Waiting for its next prompt"
	case events.TurnFail:
		return "Its turn failed"
	case events.Interrupt:
		return "Interrupted"
	case events.Compact:
		return "Compacting its context"
	case events.Exit:
		return "Stopped"
	case events.Home:
		return "Sent home"
	}
	return ""
}

// thin buckets a long history down to MaxPoints, keeping each bucket's last point (it's cumulative).
func thin(ps []Point) []Point {
	if len(ps) <= MaxPoints {
		return ps
	}
	out := make([]Point, 0, MaxPoints)
	step := float64(len(ps)) / MaxPoints
	for i := 1; i <= MaxPoints; i++ {
		out = append(out, ps[min(len(ps)-1, int(float64(i)*step)-1)])
	}
	return out
}

// args is a call's arguments in one short line.
func args(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return cut(oneLine(s), cutArgs)
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		for _, k := range []string{"command", "file_path", "path", "pattern", "url", "query", "description", "prompt"} {
			if v, ok := m[k].(string); ok && v != "" {
				return cut(oneLine(v), cutArgs)
			}
		}
	}
	return cut(oneLine(string(raw)), cutArgs)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cut is s in at most n bytes, whole characters, with an ellipsis when it was longer.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
