// Package insight keeps what every worker in the building has been through, for the overview: how
// often it called each tool, the stretches of its work, and every subagent it spawned, the ones
// long gone from behind its desk included. It only watches each worker's updates go by (its
// status, its latest tool call, its feed and its subagents), so it's the same for every provider
// that reports those. None of it is saved: a restart starts it over.
package insight

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/collate"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	// MaxSteps, MaxAgents and MaxTools are how many stretches of work, subagents and tools a
	// worker's insight keeps.
	MaxSteps  = 16
	MaxAgents = 32
	MaxTools  = 12
	// passingMs: a step of waiting about that's over this soon is left out of the trail.
	passingMs = 1500
)

type tracked struct {
	tools     map[string]int
	toolCalls int
	failed    int
	hooks     int
	turns     int
	steps     []protocol.WorkStep
	agents    []protocol.AgentRecord
	spawned   int
	// phase is where it was at its last update, whatever was put on steps since.
	phase protocol.StepPhase
	// prompted: handed a prompt, and no tool call since.
	prompted bool
	status   protocol.WorkerStatus
	pr       float64
	// seen is how many times each feed line was in its last feed: the feed is a sliding window,
	// so a line counts once, as it first shows up.
	seen map[string]int
}

var failedMark = regexp.MustCompile(`\s*✗$`)

// ToolName is the tool a feed line is about: "Bash" for "Bash: pnpm test", "Read" for
// "Read: src/a.ts ✗". A line that names no tool goes by its first word.
func ToolName(text string) string {
	t := strings.TrimSpace(failedMark.ReplaceAllString(text, ""))
	name := t
	if colon := strings.Index(t, ":"); colon > 0 {
		name = t[:colon]
	}
	name = strings.TrimSpace(name)
	if f := strings.Fields(name); len(f) > 1 {
		name = f[0]
	}
	if name == "" {
		name = "tool"
	}
	return firstUnits(name, 40)
}

// firstUnits is s cut to n UTF-16 units, as JavaScript's slice would.
func firstUnits(s string, n int) string {
	units := 0
	for i, r := range s {
		w := len(utf16.Encode([]rune{r}))
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// phaseOf is where a worker is in its work.
func phaseOf(info protocol.WorkerInfo, prompted bool) protocol.StepPhase {
	if info.PrOpening != nil && *info.PrOpening {
		return protocol.StepPhasePr
	}
	switch info.Status {
	case "starting":
		return protocol.StepPhaseStart
	case "idle":
		return protocol.StepPhaseIdle
	case "needs_input":
		return protocol.StepPhaseAsk
	case "done":
		return protocol.StepPhaseDone
	case "working":
		if info.Action != nil {
			return protocol.StepPhase(*info.Action)
		}
		if prompted {
			return protocol.StepPhasePrompt
		}
		return protocol.StepPhaseWork
	}
	return protocol.StepPhaseAsleep
}

// textOf is what a stretch that starts now is about.
func textOf(info protocol.WorkerInfo, phase protocol.StepPhase) *string {
	switch phase {
	case protocol.StepPhaseDone:
		if info.Task == nil {
			return nil
		}
		s := info.Task.Summary
		return &s
	case protocol.StepPhasePrompt:
		if info.Activity != nil {
			return info.Activity
		}
		return info.Prompt
	case protocol.StepPhaseStart, protocol.StepPhaseIdle, protocol.StepPhaseAsleep:
		return nil
	}
	return info.Activity
}

// Insight is the office's: not safe for use from more than one goroutine at once (the office
// calls it under its own lock).
type Insight struct {
	workers map[string]*tracked
}

func New() *Insight { return &Insight{workers: map[string]*tracked{}} }

func feedKey(e protocol.InsideEvent) string {
	agent, ok := "", ""
	if e.Agent != nil {
		agent = *e.Agent
	}
	if e.Ok != nil {
		ok = fmt.Sprint(*e.Ok)
	}
	return fmt.Sprint(e.At, "\x00", e.Kind, "\x00", e.Text, "\x00", agent, "\x00", ok)
}

// OnWorker notes a worker's update, as everyone on its floor is told.
func (in *Insight) OnWorker(info protocol.WorkerInfo, now float64) {
	t := in.workers[info.Id]
	if t == nil {
		t = &tracked{tools: map[string]int{}, seen: map[string]int{}}
		in.workers[info.Id] = t
	}
	// A turn starts as it gets to work from rest (not as a question of its own is answered).
	switch t.status {
	case "", "idle", "done", "starting", "exited", "offline":
		if info.Status == "working" {
			t.turns++
			t.prompted = true
		}
	}
	t.status = info.Status

	calls := 0
	now2 := map[string]int{}
	for _, e := range info.Feed {
		k := feedKey(e)
		now2[k]++
		if now2[k] <= t.seen[k] {
			continue
		}
		if e.Kind == "hook" {
			t.hooks++
		}
		if e.Kind != "tool" {
			continue
		}
		if e.Ok != nil && !*e.Ok {
			t.failed++
			continue
		}
		t.tools[ToolName(e.Text)]++
		t.toolCalls++
		calls++
	}
	if info.Feed != nil {
		t.seen = now2
	}
	if calls > 0 {
		t.prompted = false
	}

	phase := phaseOf(info, t.prompted)
	if phase != t.phase {
		t.phase = phase
		t.step(protocol.WorkStep{At: now, Phase: phase, Text: textOf(info, phase)})
	}
	if calls > 0 && len(t.steps) > 0 {
		t.steps[len(t.steps)-1].Tools += float64(calls)
	}
	// Its pull request is up: a step of its own, whatever it's doing as that lands.
	var pr float64
	if info.Pr != nil {
		pr = info.Pr.Number
	}
	if pr != 0 && pr != t.pr {
		text := fmt.Sprintf("PR #%v", pr)
		if n := len(t.steps); n > 0 && t.steps[n-1].Phase == protocol.StepPhasePr {
			t.steps[n-1].Text = &text
		} else {
			t.step(protocol.WorkStep{At: now, Phase: protocol.StepPhasePr, Text: &text})
		}
	}
	t.pr = pr

	t.agentsNow(info, now)
}

func (t *tracked) step(s protocol.WorkStep) {
	// Starting up, or idle, for no more than a blink on the way to something: not worth a line.
	if n := len(t.steps); n > 0 {
		last := t.steps[n-1]
		if (last.Phase == protocol.StepPhaseStart || last.Phase == protocol.StepPhaseIdle) && last.Tools == 0 && s.At-last.At < passingMs {
			t.steps = t.steps[:n-1]
		}
	}
	t.steps = append(t.steps, s)
	if over := len(t.steps) - MaxSteps; over > 0 {
		t.steps = slices.Delete(t.steps, 0, over)
	}
}

// agentsNow takes its subagents as they are now: new ones join the list, and the ones gone from
// the worker are done.
func (t *tracked) agentsNow(info protocol.WorkerInfo, now float64) {
	live := map[string]protocol.SubAgent{}
	for _, s := range info.Subagents {
		live[s.Id] = s
	}
	for i := range t.agents {
		a := &t.agents[i]
		s, ok := live[a.Id]
		delete(live, a.Id)
		if !ok {
			// No longer behind its desk: finished and lingered out, or its session started over.
			if a.Status == "working" {
				a.Status = "done"
				end := now
				a.EndedAt = &end
			}
			continue
		}
		a.Type, a.Task, a.Status, a.Activity, a.Tools, a.EndedAt = s.Type, s.Task, s.Status, s.Activity, s.Tools, s.EndedAt
	}
	for _, s := range info.Subagents {
		if _, ok := live[s.Id]; !ok {
			continue
		}
		delete(live, s.Id)
		t.spawned++
		t.agents = append(t.agents, protocol.AgentRecord{Id: s.Id, Type: s.Type, Task: s.Task, Status: s.Status, Activity: s.Activity, Tools: s.Tools, StartedAt: s.StartedAt, EndedAt: s.EndedAt, Turn: float64(t.turns)})
	}
	// The oldest finished ones go first.
	for len(t.agents) > MaxAgents {
		i := slices.IndexFunc(t.agents, func(a protocol.AgentRecord) bool { return a.Status == "done" })
		if i < 0 {
			i = 0
		}
		t.agents = slices.Delete(t.agents, i, i+1)
	}
}

// OnWorkerGone: a worker was sent home.
func (in *Insight) OnWorkerGone(id string) { delete(in.workers, id) }

// Of is what info has been through; empty for a worker nothing has been heard of yet.
func (in *Insight) Of(info protocol.WorkerInfo) protocol.WorkerInsight {
	t := in.workers[info.Id]
	if t == nil {
		return protocol.WorkerInsight{Tools: []protocol.WorkerInsightToolsItem{}, Steps: []protocol.WorkStep{}, Agents: []protocol.AgentRecord{}}
	}
	sorted := make([]protocol.WorkerInsightToolsItem, 0, len(t.tools))
	for name, n := range t.tools {
		sorted = append(sorted, protocol.WorkerInsightToolsItem{V0: name, V1: float64(n)})
	}
	slices.SortFunc(sorted, func(a, b protocol.WorkerInsightToolsItem) int {
		if a.V1 != b.V1 {
			return int(b.V1 - a.V1)
		}
		return collate.Compare(a.V0, b.V0)
	})
	tools := sorted
	if len(sorted) > MaxTools {
		rest := 0.0
		for _, x := range sorted[MaxTools:] {
			rest += x.V1
		}
		tools = append(slices.Clone(sorted[:MaxTools]), protocol.WorkerInsightToolsItem{V0: "other", V1: rest})
	}
	return protocol.WorkerInsight{
		Tools: tools, ToolCalls: float64(t.toolCalls), Failed: float64(t.failed), Hooks: float64(t.hooks), Turns: float64(t.turns),
		Steps: append([]protocol.WorkStep{}, t.steps...), Agents: append([]protocol.AgentRecord{}, t.agents...), Spawned: float64(t.spawned),
	}
}

// View is a floor's workers with what each has been through.
func (in *Insight) View(workers []protocol.WorkerInfo) []protocol.OverviewWorker {
	out := make([]protocol.OverviewWorker, 0, len(workers))
	for _, w := range workers {
		out = append(out, protocol.OverviewWorker{Info: w, Insight: in.Of(w)})
	}
	return out
}
