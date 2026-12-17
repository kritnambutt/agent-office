package office

// A floor's /solo, /team and /swarm projects in the office, and
// the handoffs their workers send with office-project to /office/project on the hook server.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	teamboard "github.com/kritnambutt/hive-deck/internal/board"
	"github.com/kritnambutt/hive-deck/internal/project"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/signins"
)

func init() {
	handle(map[string]handler{
		"project.inspect": projectMsg,
		"project.start":   projectMsg,
		"project.stop":    projectMsg,
		"project.retry":   projectMsg,
		"project.report":  projectMsg,
		"project.approve": projectMsg,
	})
}

// openProjects opens a floor's project runs.
func (o *Office) openProjects(f *Floor) {
	f.runs = project.Open(project.Options{
		DataDir: f.def.dataDir(), Workers: f.workers, Git: f.project.Branch != nil && *f.project.Branch != "",
		Providers:    func() []protocol.AgentProvider { return f.project.AgentProviders },
		Events:       projectEvents{o, f},
		Boards:       teamboard.Root(o.cfg.DataDir),
		HiringPaused: o.ledger.HiringPaused,
		Room:         o.machine.Room,
		Active: func(owner string) bool {
			if owner == "" {
				return o.http.Accounts.SharedPassword()
			}
			return o.http.Accounts.Get(owner) != nil
		},
		Failed:    func(run protocol.ProjectRun, verifier, report string) { o.learnFrom(f, run, verifier, report) },
		Ended:     func(run protocol.ProjectRun) { o.learnEnded(f, run) },
		Seen:      seenOf(f),
		Summarize: summarizeFor(o),
		Spent:     spentOf(f),
		Open: func() bool {
			o.mu.Lock()
			defer o.mu.Unlock()
			return slices.Contains(o.floors, f)
		},
	})
}

// projectEvents passes what a floor's project does on to the people on it, in order.
type projectEvents struct {
	o *Office
	f *Floor
}

func (e projectEvents) Run(run protocol.ProjectRun) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toFloor(e.f, protocol.ProjectRunMsg{T: "project.run", Floor: e.f.id, Run: run}, false)
}

func (e projectEvents) Toast(text, level string) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toastFloor(e.f, text, level)
}

func projectMsg(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	if f == nil || f.id != msg["floor"] {
		o.warn(c, "Choose the current project floor first.")
		return
	}
	runs := f.runs
	fail := func(why string) { o.sendTo(c, protocol.ProjectErrorMsg{T: "project.error", Floor: f.id, Error: why}) }
	switch msg["t"] {
	case "project.inspect":
		o.sendTo(c, protocol.ProjectInfoMsg{T: "project.info", Floor: f.id, Installed: runs.Installed(), Run: runs.Run()})
		return
	case "project.start":
		request, why := project.Read(msg["request"], runs.Installed())
		if why != "" {
			fail(why)
			return
		}
		signIn := ""
		for _, r := range request.Roles {
			if claudeFor(string(r.Provider)) != "" {
				signIn = signins.Claude
			}
		}
		o.withSignIn(c, signIn, func() {
			if o.floorOf(c) != f {
				return
			}
			if why := runs.Start(request, c.peer.Name, c.accountID, o.guidanceFor(f, request.Workflow)); why != "" {
				fail(why)
			}
		}, fail)
		return
	}
	run := runs.Run()
	if run == nil || run.Id != msg["id"] || run.Status != "running" {
		fail("This run is no longer active.")
		return
	}
	if !runs.Manages(c.accountID) && !c.admin {
		fail("Only the person who started the project or an admin can do that.")
		return
	}
	switch msg["t"] {
	case "project.stop":
		runs.Stop()
	case "project.retry":
		runs.Retry()
	case "project.report":
		worker, _ := msg["worker"].(string)
		report, _ := msg["report"].(string)
		if why := runs.Report(worker, report); why != "" {
			fail(why)
		}
	case "project.approve":
		stage, _ := msg["stage"].(string)
		notes, _ := msg["notes"].(string)
		if why := runs.Approve(stage, notes); why != "" {
			fail(why)
		}
	}
}

// serveOfficeProject takes a worker's handoff: only its own part, once. It can't choose the next
// worker's settings.
func (o *Office) serveOfficeProject(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, body []byte) { hookReply(w, status, string(body)) }
	if r.Method != http.MethodPost {
		reply(http.StatusMethodNotAllowed, errorBody("POST a report"))
		return
	}
	id := r.URL.Query().Get("worker")
	token := bearer.ReplaceAllString(r.Header.Get("Authorization"), "")
	raw, err := io.ReadAll(io.LimitReader(r.Body, 20_001))
	report := ""
	if err == nil && len(raw) <= 20_000 {
		report = string(raw)
	}
	o.mu.Lock()
	f := o.workerFloor(id)
	o.mu.Unlock()
	if f == nil {
		reply(http.StatusUnauthorized, errorBody("Run office-project inside your own worker terminal."))
		return
	}
	if _, ok := f.workers.Authenticate(id, token); !ok {
		reply(http.StatusUnauthorized, errorBody("Run office-project inside your own worker terminal."))
		return
	}
	if why := f.runs.Report(id, report); why != "" {
		reply(http.StatusBadRequest, errorBody(why))
		return
	}
	reply(http.StatusOK, []byte(`{"ok":true}`))
}

// serveOfficeBoard is a team's or swarm's board for its own workers: GET reads what's new (or
// what's after ?after=), POST posts the body (?kind=control for the planner or lead), GET
// /office/board/wait holds until someone mentions the worker or ?timeout= seconds pass, GET
// /office/board/swarm is where the run stands, and POST /office/board/fork hires a helper for the
// body's task (internal/board, internal/project/fork.go).
func (o *Office) serveOfficeBoard(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, v any) {
		body, _ := json.Marshal(v)
		hookReply(w, status, string(body))
	}
	wait, team := r.URL.Path == "/office/board/wait", r.URL.Path == "/office/board/team"
	status, fork := r.URL.Path == "/office/board/swarm", r.URL.Path == "/office/board/fork"
	if r.URL.Path != "/office/board" && !wait && !team && !status && !fork {
		reply(http.StatusNotFound, map[string]string{"error": "No such board call."})
		return
	}
	if (wait || team || status) && r.Method != http.MethodGet || fork && r.Method != http.MethodPost ||
		r.Method != http.MethodGet && r.Method != http.MethodPost {
		reply(http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST the board"})
		return
	}
	id, q := r.URL.Query().Get("worker"), r.URL.Query()
	token := bearer.ReplaceAllString(r.Header.Get("Authorization"), "")
	o.mu.Lock()
	f := o.workerFloor(id)
	o.mu.Unlock()
	if f == nil {
		reply(http.StatusUnauthorized, map[string]string{"error": "Run office-board inside your own worker terminal."})
		return
	}
	if _, ok := f.workers.Authenticate(id, token); !ok {
		reply(http.StatusUnauthorized, map[string]string{"error": "Run office-board inside your own worker terminal."})
		return
	}
	bd, name := f.runs.Board(id)
	if bd == nil {
		reply(http.StatusNotFound, map[string]string{"error": "You aren't on a team's board: only /team and /swarm workers have one."})
		return
	}
	after := int64(-1)
	if a, err := strconv.ParseInt(q.Get("after"), 10, 64); err == nil && a >= 0 {
		after = a
	}
	switch {
	case team:
		roster := bd.Roster()
		reply(http.StatusOK, map[string]any{"team": roster})
	case status:
		text, _ := f.runs.Status(id)
		reply(http.StatusOK, map[string]string{"status": text})
	case fork:
		raw, _ := io.ReadAll(io.LimitReader(r.Body, teamboard.MaxForkTask*4))
		helper, why := f.runs.Fork(id, string(raw))
		if why != "" {
			reply(http.StatusBadRequest, map[string]string{"error": why})
			return
		}
		reply(http.StatusOK, map[string]string{"fork": helper})
	case r.Method == http.MethodPost:
		kind := q.Get("kind")
		if kind != "" && kind != teamboard.Control {
			reply(http.StatusBadRequest, map[string]string{"error": "A post's kind is control, or none."})
			return
		}
		if kind == teamboard.Control && !f.runs.Controls(id) {
			reply(http.StatusForbidden, map[string]string{"error": "Only the planner or the lead posts control: @mention them instead."})
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, teamboard.MaxPost*4))
		seq, err := bd.Post(name, kind, string(raw))
		if err != nil {
			reply(http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		reply(http.StatusOK, map[string]int64{"seq": seq})
	case wait:
		secs, err := strconv.Atoi(q.Get("timeout"))
		if err != nil || secs < 1 || secs > teamboard.MaxWait {
			secs = teamboard.DefaultWait
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(secs)*time.Second)
		defer cancel()
		posts, called := bd.Wait(ctx, name, after)
		reply(http.StatusOK, map[string]any{"posts": posts, "called": called})
	default:
		reply(http.StatusOK, map[string]any{"posts": bd.Read(name, after)})
	}
}
