package project

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/workers"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

// The cases of tests/project.test.ts, on a fake floor.

var all = []protocol.AgentProvider{"claude", "opencode", "codex", "gemini"}

func ptr[T any](v T) *T { return &v }

func request(mode string) map[string]any {
	role := func(name, focus, provider string, extra ...string) map[string]any {
		r := map[string]any{"role": name, "focus": focus, "provider": provider}
		if len(extra) > 0 {
			r["model"] = extra[0]
		}
		return r
	}
	var roles []any
	switch mode {
	case "solo":
		roles = []any{role("Developer", "Plan, implement and verify the goal.", "claude", "opus")}
	case "team":
		roles = []any{role("Planner", "Scope", "claude", "opus"), role("Developer", "Build", "codex"), role("Lead", "Review", "claude", "opus")}
	default:
		roles = []any{role("Planner", "Scope", "claude", "opus"), role("Developer A", "Core", "codex"), role("Developer B", "UI", "gemini"), role("Lead", "Review", "claude", "opus")}
	}
	return map[string]any{"mode": mode, "goal": "ทำปฏิทินจองห้อง", "roles": roles}
}

func read(t *testing.T, in map[string]any) protocol.ProjectRequest {
	t.Helper()
	r, why := Read(in, all)
	if why != "" {
		t.Fatalf("Read: %s", why)
	}
	return r
}

type hire struct {
	workers.Hire
	id string
}

type fakeWorkers struct {
	mu       sync.Mutex
	hires    []hire
	prompts  []string
	gone     map[string]bool
	capacity int
	fail     func(n int) string
	trees    *worktrees.Trees
}

func (f *fakeWorkers) Spawn(h workers.Hire) (protocol.WorkerInfo, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		if why := f.fail(len(f.hires)); why != "" {
			return protocol.WorkerInfo{}, why
		}
	}
	id := strconv.Itoa(len(f.hires) + 1)
	f.hires = append(f.hires, hire{h, id})
	info := protocol.WorkerInfo{Id: id, Name: "Worker " + id}
	if h.Worktree {
		info.Worktree = &protocol.WorkerInfoWorktree{Branch: "topic-" + id}
	}
	return info, ""
}

func (f *fakeWorkers) Get(id string) (protocol.WorkerInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range f.hires {
		if h.id == id {
			info := protocol.WorkerInfo{Id: id, Name: "Worker " + id}
			if h.Worktree {
				info.Worktree = &protocol.WorkerInfoWorktree{Branch: "topic-" + id}
			}
			return info, true
		}
	}
	return protocol.WorkerInfo{}, false
}

// Desk 1 is taken by someone else.
func (f *fakeWorkers) FreeSeat() (workers.Seat, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hires) >= f.capacity {
		return workers.Seat{}, false
	}
	return workers.Seat{ID: "desk-" + strconv.Itoa(len(f.hires)+2)}, true
}

func (f *fakeWorkers) FreeSeats() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.capacity - len(f.hires)
}

func (f *fakeWorkers) Prompt(id, text, by string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone[id] {
		return "Worker is not running"
	}
	f.prompts = append(f.prompts, id+": "+text)
	return ""
}

func (f *fakeWorkers) Installed(list []protocol.AgentProvider) []protocol.AgentProvider { return list }
func (f *fakeWorkers) Trees() *worktrees.Trees                                          { return f.trees }

func (f *fakeWorkers) list() []hire {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hire(nil), f.hires...)
}

type floor struct {
	p      *Project
	w      *fakeWorkers
	paused string
	closed bool
	mu     sync.Mutex
}

func (fl *floor) settle() { fl.p.Settle() }

func open(t *testing.T, git bool) *floor {
	t.Helper()
	dir := t.TempDir()
	fl := &floor{w: &fakeWorkers{capacity: 10, trees: worktrees.New(dir, dir)}}
	fl.p = Open(fl.options(dir, git))
	t.Cleanup(fl.p.Close)
	return fl
}

func (fl *floor) options(dir string, git bool) Options {
	return Options{
		DataDir: dir, Workers: fl.w, Git: git,
		Providers: func() []protocol.AgentProvider { return all },
		HiringPaused: func() string {
			fl.mu.Lock()
			defer fl.mu.Unlock()
			return fl.paused
		},
		Active: func(owner string) bool { return owner == "" || owner == "owner" },
		Open: func() bool {
			fl.mu.Lock()
			defer fl.mu.Unlock()
			return !fl.closed
		},
	}
}

func TestRead(t *testing.T) {
	if _, why := Read(request("swarm"), []protocol.AgentProvider{"claude"}); why == "" {
		t.Fatal("a swarm of uninstalled CLIs was taken")
	}
	for _, bad := range []map[string]any{{"goal": " "}, {"goal": strings.Repeat("a", 5001)}, {"mode": "team"}, {"roles": []any{}}, {"roles": []any{nil}}} {
		in := request("swarm")
		for k, v := range bad {
			in[k] = v
		}
		if _, why := Read(in, all); why == "" {
			t.Errorf("took %v", bad)
		}
	}
	for _, patch := range []map[string]any{{"role": "planner"}, {"provider": "custom"}, {"effort": "unlimited"}, {"model": "--bad"}, {"focus": 4}} {
		in := request("swarm")
		last := in["roles"].([]any)[3].(map[string]any)
		for k, v := range patch {
			last[k] = v
		}
		if _, why := Read(in, all); why == "" {
			t.Errorf("took %v", patch)
		}
	}
	in := request("swarm")
	last := in["roles"].([]any)[3].(map[string]any)
	last["report"], last["worker"] = "finished", map[string]any{"id": "forged"}
	r := read(t, in)
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "forged") || strings.Contains(string(b), "finished") {
		t.Fatalf("a forged assignment came through: %s", b)
	}
}

func TestSwarm(t *testing.T) {
	fl := open(t, true)
	in := request("swarm")
	dev := in["roles"].([]any)[2].(map[string]any)
	dev["provider"], dev["model"] = "opencode", "github-copilot/gemini-4-neon"
	if why := fl.p.Start(read(t, in), "Yo", "owner", ""); why != "" {
		t.Fatal(why)
	}
	if fl.p.Start(read(t, request("swarm")), "Yo", "", "") == "" {
		t.Fatal("a second run started")
	}
	fl.settle()
	h := fl.w.list()
	if len(h) != 1 || !strings.Contains(h[0].Prompt, "without editing") || !strings.Contains(h[0].Prompt, "office-project") {
		t.Fatalf("planner: %+v", h)
	}
	if fl.p.Report("other", "not mine") == "" || fl.p.Report("1", strings.Repeat(" ", 30)) == "" {
		t.Fatal("a bad report was taken")
	}
	if why := fl.p.Report("1", "Split by API and UI"); !strings.Contains(why, "plan.json isn't valid") {
		t.Fatalf("a plan that isn't JSON: %q", why)
	}
	if why := fl.p.Report("1", twoParts); why != "" {
		t.Fatal(why)
	}
	if fl.p.Report("1", "replay") == "" {
		t.Fatal("a second report was taken")
	}
	fl.settle()
	h = fl.w.list()
	if len(h) != 3 || *h[2].Model != "github-copilot/gemini-4-neon" || !strings.Contains(h[2].Prompt, "Split by API and UI") ||
		!strings.Contains(h[2].Prompt, "Your assignment\nDeveloper B: The screens\n  Files: web/app.ts") {
		t.Fatalf("builders: %+v", h)
	}
	fl.p.Report("3", "UI commit bbb")
	fl.settle()
	if n := len(fl.w.list()); n != 3 {
		t.Fatalf("the lead came early: %d hires", n)
	}
	fl.p.Report("2", "API commit aaa")
	fl.settle()
	h = fl.w.list()
	if len(h) != 4 {
		t.Fatalf("no lead: %d hires", len(h))
	}
	desks := map[string]bool{}
	for _, x := range h {
		if !x.Worktree || x.DeskID == "desk-1" || x.By != "Yo" {
			t.Fatalf("hire %+v", x)
		}
		desks[x.DeskID] = true
	}
	if len(desks) != 4 {
		t.Fatalf("desks %v", desks)
	}
	if !regexp.MustCompile(`(?s)topic-2.*API commit aaa.*topic-3.*UI commit bbb`).MatchString(h[3].Prompt) {
		t.Fatalf("lead's brief: %s", h[3].Prompt)
	}
	fl.p.Report("4", "Integrated and verified.")
	if fl.p.Run().Status != "done" || fl.p.Report("4", "again") == "" {
		t.Fatalf("run %+v", fl.p.Run())
	}
}

func TestCapacityAndBudget(t *testing.T) {
	fl := open(t, true)
	fl.w.capacity = 2
	if fl.p.Start(read(t, request("team")), "Yo", "", "") == "" {
		t.Fatal("a team started without room")
	}
	fl.w.capacity = 4
	fl.paused = "budget"
	if why := fl.p.Start(read(t, request("swarm")), "Yo", "", ""); why != "budget" {
		t.Fatalf("paused: %q", why)
	}
	fl.paused = ""
	fl.p.Start(read(t, request("swarm")), "Yo", "", "")
	fl.settle()
	fl.w.mu.Lock()
	fl.w.fail = func(n int) string {
		if n == 2 {
			return "could not create worktree"
		}
		return ""
	}
	fl.w.mu.Unlock()
	fl.p.Report("1", twoParts)
	fl.settle()
	if n := len(fl.w.list()); n != 2 || !strings.Contains(*fl.p.Run().Error, "worktree") {
		t.Fatalf("%d hires, run %+v", n, fl.p.Run())
	}
	fl.w.mu.Lock()
	fl.w.fail = nil
	fl.w.mu.Unlock()
	fl.mu.Lock()
	fl.paused = "budget"
	fl.mu.Unlock()
	fl.p.Retry()
	fl.settle()
	if *fl.p.Run().Error != "budget" {
		t.Fatalf("run %+v", fl.p.Run())
	}
	fl.mu.Lock()
	fl.paused = ""
	fl.mu.Unlock()
	fl.p.Retry()
	fl.p.Retry()
	fl.settle()
	var got []string
	for _, h := range fl.w.list() {
		got = append(got, h.Provider)
	}
	if strings.Join(got, ",") != "claude,codex,gemini" {
		t.Fatalf("hired %v", got)
	}
}

func TestStopAndClosedFloor(t *testing.T) {
	fl := open(t, true)
	fl.p.Start(read(t, request("swarm")), "Yo", "", "")
	fl.p.Stop()
	fl.settle()
	if n := len(fl.w.list()); n != 0 {
		t.Fatalf("%d hired after a stop", n)
	}
	fl.p.Start(read(t, request("swarm")), "Yo", "", "")
	fl.settle()
	fl.mu.Lock()
	fl.closed = true
	fl.mu.Unlock()
	fl.p.Report("1", twoParts)
	fl.settle()
	if n := len(fl.w.list()); n != 1 {
		t.Fatalf("%d hired on a closed floor", n)
	}
}

func TestSoloWithoutGit(t *testing.T) {
	fl := open(t, false)
	fl.p.Start(read(t, request("solo")), "Yo", "", "")
	fl.settle()
	h := fl.w.list()
	if len(h) != 1 || h[0].Worktree || !strings.Contains(h[0].Prompt, "do the work yourself") {
		t.Fatalf("hires %+v", h)
	}
	fl.p.Report("1", "Complete")
	fl.settle()
	if fl.p.Run().Status != "done" || len(fl.w.list()) != 1 {
		t.Fatalf("run %+v", fl.p.Run())
	}
}

func TestOwnerAndRestore(t *testing.T) {
	dir := t.TempDir()
	fl := &floor{w: &fakeWorkers{capacity: 10, trees: worktrees.New(dir, dir)}}
	fl.p = Open(fl.options(dir, true))
	fl.p.Start(read(t, request("team")), "Yo", "owner", "")
	fl.settle()
	if !fl.p.Manages("owner") || fl.p.Manages("someone-else") {
		t.Fatal("wrong manager")
	}
	fl.p.Report("1", "Make an API")
	fl.settle()
	fl.p.Close()
	// A restart keeps the run and its handoffs, and never hires by itself.
	again := Open(fl.options(dir, true))
	defer again.Close()
	run := again.Run()
	if run == nil || run.Status != "running" || *run.Roles[0].Report != "Make an API" || run.Roles[1].Worker.Id != "2" || !again.Manages("owner") {
		t.Fatalf("restored %+v", run)
	}
	if run.Error != nil {
		t.Fatalf("a run whose worker is still at work got an error: %s", *run.Error)
	}
	if why := again.Report("2", "Built"); why != "" {
		t.Fatal(why)
	}
	again.Settle()
	if n := len(fl.w.list()); n != 3 {
		t.Fatalf("%d hires after the restart", n)
	}
}

func TestCommand(t *testing.T) {
	var got struct{ path, query, auth, body string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(r.Body)
		got.path, got.query, got.auth, got.body = r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), b.String()
		if got.body == "refuse" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"Already handed off."}`))
		}
	}))
	defer srv.Close()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL + "/x", "AGENT_OFFICE_WORKER_ID": "w 1", "AGENT_OFFICE_HOOK_TOKEN": "tok"}
	run := func(stdin string, tty bool, env map[string]string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := Main(Command{Stdin: strings.NewReader(stdin), StdinIsTTY: tty, Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }})
		return code, out.String(), errOut.String()
	}
	if code, out, _ := run("  the plan \n", false, env); code != 0 || out != "Handoff received. The office will coordinate the remaining work.\n" ||
		got.path != "/office/project" || got.query != "worker=w+1" || got.auth != "Bearer tok" || got.body != "the plan" {
		t.Fatalf("%d %q %+v", code, out, got)
	}
	for _, c := range []struct {
		stdin string
		tty   bool
		env   map[string]string
		want  string
	}{
		{"x", false, map[string]string{}, "office-project: Run this inside an Agent Office worker.\n"},
		{"x", true, env, "office-project: Pipe your handoff to office-project on stdin.\n"},
		{" ", false, env, "office-project: Send a plan of up to 4000 characters or a report of up to 2000.\n"},
		{"refuse", false, env, "office-project: Already handed off.\n"},
	} {
		if code, _, errOut := run(c.stdin, c.tty, c.env); code != 1 || errOut != c.want {
			t.Errorf("%q: %d %q", c.stdin, code, errOut)
		}
	}
}

// The briefs word for word: the Node office wrote the first ones (scripts/go-project-vectors.ts),
// and the swarm's plan.json and handoff.md lines came after it.
func TestBriefs(t *testing.T) {
	data, err := os.ReadFile("testdata/briefs.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Run   protocol.ProjectRun
		Index int
		Git   bool
		Brief string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := Brief(&c.Run, c.Index, c.Git); got != c.Brief {
			t.Errorf("%s %d git=%v:\n%s\nwant\n%s", c.Run.Mode, c.Index, c.Git, got, c.Brief)
		}
	}
}

// A team's workers share a board: the office posts the brief, who joined and each handoff, and a
// restart finds it again. A solo has none.
func TestBoard(t *testing.T) {
	dir := t.TempDir()
	fl := &floor{w: &fakeWorkers{capacity: 10, trees: worktrees.New(dir, dir)}}
	opts := fl.options(dir, true)
	opts.Boards = filepath.Join(dir, "swarms")
	fl.p = Open(opts)
	fl.p.Start(read(t, request("team")), "Yo", "", "")
	fl.settle()
	bd, name := fl.p.Board("1")
	if bd == nil || name != "Worker 1" || !strings.HasSuffix(fl.w.list()[0].Prompt, BoardNote) {
		t.Fatalf("board %v %q", bd, name)
	}
	if b, _ := fl.p.Board("someone"); b != nil {
		t.Fatal("a stranger got the board")
	}
	fl.p.Report("1", "Make an API")
	fl.settle()
	var got []string
	for _, p := range bd.Read("nobody", 0) {
		got = append(got, p.Agent+"/"+p.Kind+": "+strings.SplitN(p.Text, "\n", 2)[0])
	}
	want := "office/brief: team by Yo · Planner, Developer, Lead|office/: Worker 1 joined as Planner.|Worker 1/handoff: Make an API|office/: Worker 2 joined as Developer."
	if strings.Join(got, "|") != want {
		t.Fatalf("board:\n%s", strings.Join(got, "|"))
	}
	fl.p.Close()
	again := Open(opts)
	defer again.Close()
	if b, name := again.Board("2"); b == nil || b.ID != bd.ID || name != "Worker 2" {
		t.Fatalf("after a restart: %v %q", b, name)
	}

	solo := open(t, false)
	solo.p.o.Boards = filepath.Join(dir, "solo")
	solo.p.Start(read(t, request("solo")), "Yo", "", "")
	solo.settle()
	if b, _ := solo.p.Board("1"); b != nil || strings.Contains(solo.w.list()[0].Prompt, "office-board") {
		t.Fatal("a solo got a board")
	}
}
