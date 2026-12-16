package office

// A floor's /solo, /team and /swarm projects in the office (src/server/ws/handlers/project.ts), and
// the handoffs their workers send with office-project to /office/project on the hook server
// (src/server/hooks/project.ts).

import (
	"io"
	"net/http"
	"slices"

	"github.com/kritnambutt/agent-office/internal/project"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{
		"project.inspect": projectMsg,
		"project.start":   projectMsg,
		"project.stop":    projectMsg,
		"project.retry":   projectMsg,
		"project.report":  projectMsg,
	})
}

// openProjects opens a floor's project runs.
func (o *Office) openProjects(f *Floor) {
	f.runs = project.Open(project.Options{
		DataDir: f.def.dataDir(), Workers: f.workers, Git: f.project.Branch != nil && *f.project.Branch != "",
		Providers:    func() []protocol.AgentProvider { return f.project.AgentProviders },
		Events:       projectEvents{o, f},
		HiringPaused: o.ledger.HiringPaused,
		Active: func(owner string) bool {
			if owner == "" {
				return o.http.Accounts.SharedPassword()
			}
			return o.http.Accounts.Get(owner) != nil
		},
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
		if why == "" {
			why = runs.Start(request, c.peer.Name, c.accountID)
		}
		if why != "" {
			fail(why)
		}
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
