package office

// The learning loop (internal/learn): a floor keeps the mistakes its runs made (a checker's FAIL,
// a run that ended still failing, a note an admin writes down), their lessons go into the briefs
// of later runs of the same workflow, and an admin can have a skill rewritten from them, either
// live at once on trial or only once a judge finds the rewrite beats what's live on those cases.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/learn"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{
		"learn.get":     learnMsg,
		"learn.note":    learnMsg,
		"learn.dismiss": learnMsg,
		"learn.revise":  learnMsg,
		"learn.use":     learnMsg,
	})
}

var (
	floorCases sync.Map // a floor's data folder → *learn.Cases
	learnBusy  sync.Map // a floor's id → what it's doing, like "Rewriting deploy"
)

// MaxLessons is how many lessons go into one run's brief.
const MaxLessons = 6

func casesOf(f *Floor) *learn.Cases {
	dir := f.def.dataDir()
	c, _ := floorCases.LoadOrStore(dir, learn.Open(dir))
	return c.(*learn.Cases)
}

// skillsOf is where scope's skills are: the machine's (with the office's own) or the floor's.
func (o *Office) skillsOf(f *Floor, scope any) (learn.Skills, bool) {
	switch scope {
	case "machine":
		return learn.Skills{Data: o.cfg.DataDir, Builtins: true}, true
	case "floor":
		return learn.Skills{Data: f.def.dataDir()}, true
	}
	return learn.Skills{}, false
}

func (o *Office) learnState(f *Floor) protocol.LearnState {
	cases := casesOf(f).List()
	if len(cases) > 100 {
		cases = cases[:100]
	}
	machine, _ := o.skillsOf(f, "machine")
	floor, _ := o.skillsOf(f, "floor")
	s := protocol.LearnState{Cases: cases, Machine: machine.List(), Floor: floor.List()}
	if b, ok := learnBusy.Load(f.id); ok {
		busy := b.(string)
		s.Busy = &busy
	}
	return s
}

// learnChanged tells everyone on f what it has learned now; learnChangedLocked is the same from a
// handler, which runs holding o.mu.
func (o *Office) learnChanged(f *Floor) {
	state := o.learnState(f)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.toFloor(f, protocol.LearnStateMsg{T: "learn.state", Floor: f.id, State: state}, false)
}

func (o *Office) learnChangedLocked(f *Floor) {
	o.toFloor(f, protocol.LearnStateMsg{T: "learn.state", Floor: f.id, State: o.learnState(f)}, false)
}

func (o *Office) learnToast(f *Floor, text, level string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.toastFloor(f, text, level)
}

// guidanceFor is what a run of the named workflow is told beyond its brief: the workflow's own
// guidance, then the lessons the floor has kept for it.
func (o *Office) guidanceFor(f *Floor, name *string) string {
	g := o.workflowGuidance(f, name)
	wf := ""
	if name != nil {
		wf = *name
	}
	lessons := casesOf(f).Lessons(wf, MaxLessons)
	if len(lessons) == 0 {
		return g
	}
	var b strings.Builder
	b.WriteString(g)
	if g != "" {
		b.WriteString("\n\n")
	}
	b.WriteString("Mistakes made here before, so don't repeat them:\n")
	for _, l := range lessons {
		b.WriteString("- " + l + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// learnFrom keeps a checker's FAIL as a case, then asks for a better lesson than its first line.
func (o *Office) learnFrom(f *Floor, run protocol.ProjectRun, verifier, report string) {
	k, err := casesOf(f).Add(protocol.LearnCase{Kind: "verify-fail", Goal: run.Goal, Workflow: run.Workflow, By: verifier, Report: report})
	if err != nil {
		return
	}
	o.learnChanged(f)
	ask := askerOf(o)
	go func() {
		lesson, err := learn.Lesson(context.Background(), ask, k)
		if err != nil {
			return
		}
		casesOf(f).Update(k.Id, func(c *protocol.LearnCase) { c.Lesson = lesson })
		o.learnChanged(f)
	}()
}

// learnEnded marks a run's last FAIL as one the run couldn't fix.
func (o *Office) learnEnded(f *Floor, run protocol.ProjectRun) {
	if run.Failed == nil || !*run.Failed {
		return
	}
	for _, k := range casesOf(f).List() {
		if k.Kind == "verify-fail" && k.Goal == learn.Cut(strings.TrimSpace(run.Goal), learn.MaxReport) {
			casesOf(f).Update(k.Id, func(c *protocol.LearnCase) { c.Kind = "run-failed" })
			o.learnChanged(f)
			return
		}
	}
}

func learnMsg(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	if f == nil || f.id != msg["floor"] {
		o.warn(c, "Choose the current project floor first.")
		return
	}
	fail := func(why string) { o.sendTo(c, protocol.LearnErrorMsg{T: "learn.error", Floor: f.id, Error: why}) }
	if msg["t"] == "learn.get" {
		o.sendTo(c, protocol.LearnStateMsg{T: "learn.state", Floor: f.id, State: o.learnState(f)})
		return
	}
	if !c.admin {
		fail("Only admins can change what the office has learned.")
		return
	}
	switch msg["t"] {
	case "learn.note":
		text, _ := msg["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" || len(text) > learn.MaxReport {
			fail("Write the mistake in a line or two.")
			return
		}
		k := protocol.LearnCase{Kind: "note", By: c.peer.Name, Report: text, Lesson: text}
		if w, _ := msg["workflow"].(string); w != "" {
			k.Workflow = &w
		}
		if _, err := casesOf(f).Add(k); err != nil {
			fail(err.Error())
			return
		}
	case "learn.dismiss":
		id, _ := msg["id"].(string)
		if ok, _ := casesOf(f).Update(id, func(k *protocol.LearnCase) { d := true; k.Dismissed = &d }); !ok {
			fail("That mistake isn't kept any more.")
			return
		}
	case "learn.use":
		sk, ok := o.skillsOf(f, msg["scope"])
		name, _ := msg["skill"].(string)
		n, _ := msg["n"].(float64)
		if !ok {
			return
		}
		if err := sk.Use(name, int(n), "live"); err != nil {
			fail(err.Error())
			return
		}
	case "learn.revise":
		sk, ok := o.skillsOf(f, msg["scope"])
		name, _ := msg["skill"].(string)
		mode, _ := msg["mode"].(string)
		if !ok || mode != "trial" && mode != "eval" {
			return
		}
		live, _, err := sk.Live(name)
		if err != nil {
			fail("There's no skill called " + name + " here.")
			return
		}
		cases := casesOf(f).Open(12)
		if len(cases) == 0 {
			fail("No mistakes are kept on this floor yet, so there's nothing to rewrite it from.")
			return
		}
		if _, busy := learnBusy.LoadOrStore(f.id, "Rewriting "+name); busy {
			fail("The office is already rewriting a skill on this floor.")
			return
		}
		o.learnChangedLocked(f)
		go o.revise(f, sk, name, live, mode, c.peer.Name, cases)
		return
	default:
		return
	}
	o.learnChangedLocked(f)
}

// revise rewrites a skill from cases and, in trial mode, makes it live on trial; in eval mode it
// judges the rewrite first and makes it live only if it's better.
func (o *Office) revise(f *Floor, sk learn.Skills, name, live, mode, by string, cases []protocol.LearnCase) {
	defer func() {
		learnBusy.Delete(f.id)
		o.learnChanged(f)
	}()
	ctx, ask := context.Background(), askerOf(o)
	text, note, changed, err := learn.Revise(ctx, ask, name, live, cases)
	if err != nil {
		o.learnToast(f, "Couldn't rewrite "+name+": "+err.Error(), "warn")
		return
	}
	if !changed {
		o.learnToast(f, "None of the kept mistakes is about "+name+", so it stays as it is.", "info")
		return
	}
	n, err := sk.Propose(name, text, by, note)
	if err != nil {
		o.learnToast(f, "Couldn't keep the rewrite of "+name+": "+err.Error(), "warn")
		return
	}
	if mode == "trial" {
		if err := sk.Use(name, n, "trial"); err != nil {
			o.learnToast(f, "Couldn't make the rewrite of "+name+" live: "+err.Error(), "warn")
			return
		}
		o.learnToast(f, "Rewrote "+name+" and new workers get it now, on trial. Keep or undo it in Settings › Learning.", "info")
		return
	}
	learnBusy.Store(f.id, "Judging "+name)
	o.learnChanged(f)
	e, err := learn.Judge(ctx, ask, live, text, cases, time.Now())
	if err != nil {
		o.learnToast(f, "Rewrote "+name+" but couldn't judge it: "+err.Error()+". It waits in Settings › Learning.", "warn")
		return
	}
	sk.SetEval(name, n, e)
	if e.Verdict != "better" {
		o.learnToast(f, fmt.Sprintf("The rewrite of %s won %.0f and lost %.0f of %.0f cases, so the old one stays live.", name, e.Wins, e.Losses, e.Cases), "info")
		return
	}
	if err := sk.Use(name, n, "live"); err != nil {
		o.learnToast(f, "Couldn't make the rewrite of "+name+" live: "+err.Error(), "warn")
		return
	}
	o.learnToast(f, fmt.Sprintf("The rewrite of %s won %.0f and lost %.0f of %.0f cases, so it's live now.", name, e.Wins, e.Losses, e.Cases), "info")
}
