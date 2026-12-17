package agentstats

import (
	"encoding/json"
	"testing"

	"github.com/kritnambutt/agent-office/internal/events"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func TestFold(t *testing.T) {
	no := false
	evs := []events.Event{
		{At: 1000, Kind: events.Hire, Name: "Ada", Provider: "claude", By: "can", Text: "Fix the login test"},
		{At: 1100, Kind: events.Prompt, Text: "Fix the login test", Model: "opus"},
		{At: 1200, Kind: events.ToolStart, Tool: "Bash", Call: "a", Args: json.RawMessage(`{"command":"go test ./..."}`)},
		{At: 1700, Kind: events.ToolEnd, Tool: "Bash", Call: "a", OK: &no},
		{At: 1800, Kind: events.ToolStart, Tool: "Read", Call: "b"},
		{At: 1900, Kind: events.ToolEnd, Tool: "Read", Call: "b"},
		{At: 2000, Kind: events.Usage, Usage: &protocol.Usage{Input: 100, CacheRead: 900, Output: 50, Calls: 2, Cost: 0.5}},
		{At: 2100, Kind: events.SubagentStart, AgentType: "Explore"},
		{At: 2200, Kind: events.TurnEnd},
		{At: 3000, Kind: events.Ask, By: "can", Text: "Now the signup test"},
		{At: 3100, Kind: events.Compact},
		{At: 3200, Kind: events.ToolStart, Tool: "Edit", Call: "c"},
	}
	p := Fold("w1", evs)
	if p.Name != "Ada" || p.Provider != "claude" || len(p.Models) != 1 || p.Events != len(evs) {
		t.Fatalf("who: %+v", p)
	}
	if len(p.Prompts) != 2 || p.Prompts[1].Text != "Now the signup test" {
		t.Errorf("prompts (the CLI taking the office's prompt isn't a second one): %+v", p.Prompts)
	}
	if p.Doing != "Running Edit" || len(p.Running) != 1 || p.Running[0] != "Edit" {
		t.Errorf("now: %q %v", p.Doing, p.Running)
	}
	if p.Context != 500 || p.Total.Tokens() != 1050 || len(p.History) != 1 || len(p.Compacts) != 1 {
		t.Errorf("tokens: context %v total %v history %v", p.Context, p.Total.Tokens(), p.History)
	}
	if p.Tools[0].Name != "Bash" || p.Tools[0].Fails != 1 || p.Tools[0].TotalMs != 500 || len(p.Calls) != 3 || p.Calls[0].Args != "go test ./..." {
		t.Errorf("tools: %+v calls %+v", p.Tools, p.Calls)
	}
	if p.Turns.Done != 1 || p.Turns.TotalMs != 1100 || p.Agents["Explore"] != 1 {
		t.Errorf("turns %+v agents %v", p.Turns, p.Agents)
	}

	f := Gather([]Profile{p, Fold("w2", evs[:4])}, func(w string) bool { return w == "w1" })
	if len(f.Workers) != 2 || !f.Workers[0].Live || f.Workers[0].ToolFails != 1 || f.Tools[0].Name != "Bash" || f.Tools[0].Calls != 2 {
		t.Errorf("floor: %+v", f)
	}
}

func TestThin(t *testing.T) {
	var ps []Point
	for i := range 1000 {
		ps = append(ps, Point{At: int64(i), Input: float64(i)})
	}
	out := thin(ps)
	if len(out) != MaxPoints || out[len(out)-1].Input != 999 {
		t.Errorf("thin: %d points, last %v", len(out), out[len(out)-1])
	}
}
