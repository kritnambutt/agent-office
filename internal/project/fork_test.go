package project

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/board"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

// A member hands side tasks to helpers of its own: at most two going at once, never a helper's
// own, and the helper's handoff wakes the member on the board without moving the run on.
func TestFork(t *testing.T) {
	dir := t.TempDir()
	fl := &floor{w: &fakeWorkers{capacity: 10, trees: worktrees.New(dir, dir)}}
	opts := fl.options(dir, true)
	opts.Boards = filepath.Join(dir, "swarms")
	fl.p = Open(opts)
	defer fl.p.Close()
	if _, why := fl.p.Fork("1", "x"); why == "" {
		t.Fatal("forked with no run")
	}
	fl.p.Start(read(t, request("team")), "Yo", "", "")
	fl.settle()
	if !fl.p.Controls("1") {
		t.Fatal("the planner can't post control")
	}
	if _, why := fl.p.Fork("1", " "); why == "" {
		t.Fatal("an empty task was taken")
	}
	helper, why := fl.p.Fork("1", "Write the fixtures")
	if why != "" || helper != "Worker 2" {
		t.Fatalf("fork %q %q", helper, why)
	}
	h := fl.w.list()[1]
	if h.Provider != fl.w.list()[0].Provider || !h.Worktree || !strings.Contains(h.Prompt, "helper Worker 1 (Planner)") ||
		!strings.Contains(h.Prompt, "Your task\nWrite the fixtures") || !strings.HasSuffix(h.Prompt, BoardNote) {
		t.Fatalf("helper hired as %+v", h)
	}
	if _, why := fl.p.Fork("2", "more"); !strings.Contains(why, "helper can't fork") {
		t.Fatalf("a helper forked: %q", why)
	}
	if fl.p.Controls("2") {
		t.Fatal("a helper may post control")
	}
	if _, why := fl.p.Fork("1", "Second"); why != "" {
		t.Fatal(why)
	}
	if _, why := fl.p.Fork("1", "Third"); !strings.Contains(why, "2 helpers going") {
		t.Fatalf("a third fork: %q", why)
	}
	bd, name := fl.p.Board("2")
	if bd == nil || name != "Worker 2" {
		t.Fatalf("the helper's board %v %q", bd, name)
	}
	status, ok := fl.p.Status("2")
	if !ok || !strings.Contains(status, "team · running") || !strings.Contains(status, "- Planner (Plan): Worker 1") ||
		!strings.Contains(status, "- Developer (Build): not hired yet") || !strings.Contains(status, "- Worker 2 for Worker 1, working: Write the fixtures") {
		t.Fatalf("status %v:\n%s", ok, status)
	}
	if _, ok := fl.p.Status("stranger"); ok {
		t.Fatal("a stranger read the status")
	}

	// The planner waits; the helper's handoff wakes it and frees a slot, and the run stays put.
	woke := make(chan bool)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, called := bd.Wait(ctx, "Worker 1", -1)
		woke <- called
	}()
	time.Sleep(50 * time.Millisecond)
	if why := fl.p.Report("2", "Fixtures in testdata/, on topic-2"); why != "" {
		t.Fatal(why)
	}
	if !<-woke {
		t.Fatal("the planner wasn't woken")
	}
	if why := fl.p.Report("2", "again"); why != "Already handed off." {
		t.Fatalf("handed off twice: %q", why)
	}
	fl.settle()
	run := fl.p.Run()
	if len(run.Forks) != 2 || run.Forks[0].Report == nil || run.Roles[1].Worker != nil || len(fl.w.list()) != 3 {
		t.Fatalf("run %+v", run)
	}
	if _, why := fl.p.Fork("1", "Third"); why != "" {
		t.Fatalf("no slot after a handoff: %q", why)
	}
	posts := bd.Read("nobody", 0)
	var handoff string
	for _, p := range posts {
		if p.Agent == "Worker 2" && p.Kind == "handoff" {
			handoff = p.Text
		}
	}
	if handoff != "@Worker 1 Fixtures in testdata/, on topic-2" {
		t.Fatalf("handoff %q", handoff)
	}
	// A restart keeps its helpers on the board.
	fl.p.Close()
	again := Open(opts)
	defer again.Close()
	if b, name := again.Board("3"); b == nil || name != "Worker 3" {
		t.Fatalf("after a restart: %v %q", b, name)
	}
	if r := again.Run(); len(r.Forks) != 3 || r.Forks[0].Report == nil || *r.Forks[0].Worker.Branch != "topic-2" {
		t.Fatalf("forks after a restart: %+v", r.Forks)
	}
}

// What a run kept of its plan, spending and helpers comes back only if it still checks out.
func TestLoadSwarm(t *testing.T) {
	var raw map[string]any
	in := `{"plan":` + twoParts + `,"spent":1.25,"forks":[
		{"by":"Worker 1","role":"Planner","task":"Fixtures","worker":{"id":"4","name":"Worker 4","branch":"b"},"report":"done"},
		{"by":"Worker 1","role":"Planner","task":"","worker":{"id":"5","name":"Worker 5"}},
		{"by":"Worker 1","task":"no role","worker":{"id":"6","name":"Worker 6"}}]}`
	if err := json.Unmarshal([]byte(in), &raw); err != nil {
		t.Fatal(err)
	}
	run := read(t, request("swarm"))
	r := &protocol.ProjectRun{Mode: run.Mode, Roles: steps(run.Roles), Budget: ptr(5.0)}
	loadSwarm(r, raw)
	if r.Plan == nil || r.Spent == nil || *r.Spent != 1.25 || len(r.Forks) != 1 || *r.Forks[0].Report != "done" {
		t.Fatalf("loaded %+v", r)
	}
	team := &protocol.ProjectRun{Mode: "team", Roles: r.Roles}
	loadSwarm(team, raw)
	if team.Plan != nil || team.Spent != nil {
		t.Fatalf("a team took a plan or spending without a budget: %+v", team)
	}
}

func steps(roles []protocol.ProjectRole) []protocol.ProjectStep {
	out := make([]protocol.ProjectStep, len(roles))
	for i, r := range roles {
		out[i] = protocol.ProjectStep{Provider: r.Provider, Role: r.Role, Focus: r.Focus, Kind: r.Kind}
	}
	return out
}

// A control post wakes everyone but its poster.
func TestControlWakesEveryone(t *testing.T) {
	b, err := board.Create(t.TempDir(), "t", "g")
	if err != nil {
		t.Fatal(err)
	}
	b.Join("Ana", "Planner", "", "")
	b.Join("Byte", "Developer", "", "")
	b.Post("Ana", board.Control, "Stop: the API changed")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if posts, called := b.Wait(ctx, "Byte", 0); !called || len(posts) != 1 {
		t.Fatalf("Byte: %v %v", called, posts)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if _, called := b.Wait(ctx2, "Ana", 0); called {
		t.Fatal("its own control post woke Ana")
	}
}
