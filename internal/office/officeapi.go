package office

import (
	"encoding/json"
	"errors"
	"github.com/kritnambutt/agent-office/internal/providers"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/httpapi"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/schedule"
	"github.com/kritnambutt/agent-office/internal/workers"
)

// scheduleTick is how often the office looks for scheduled jobs that are due.
const scheduleTick = 30 * time.Second

// openSchedules opens the scheduled jobs, starts their clock and serves the Office API, which the
// web server lets through once its token checks out (httpapi/routes_officeapi.go).
func (o *Office) openSchedules() {
	o.schedules = schedule.Open(o.cfg.DataDir, o.scheduledHire, nil)
	go o.schedules.Run(o.done, scheduleTick)
	o.http.OfficeAPI = o.serveOfficeAPI
}

// apiFloor is floor id, or the office's first floor for ""; nil when there's no such floor open.
func (o *Office) apiFloor(id string) *Floor {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, f := range o.floors {
		if id == "" || f.id == id {
			return f
		}
	}
	return nil
}

// apiHire hires a worker on f with ask, as who: the worker, or why not.
func (o *Office) apiHire(f *Floor, ask hireRequest, who string) (protocol.WorkerInfo, string) {
	desk := ask.desk
	if desk == "" {
		seat, ok := f.workers.FreeSeat()
		if !ok {
			return protocol.WorkerInfo{}, "Every desk and bean bag is taken: send someone home first"
		}
		desk = seat.ID
	}
	worktree := f.project.Branch != nil && *f.project.Branch != ""
	if ask.worktree != nil {
		worktree = *ask.worktree
	}
	if worktree {
		f.workers.Trees().Fetch()
		o.mu.Lock()
		open := slices.Contains(o.floors, f)
		o.mu.Unlock()
		if !open {
			return protocol.WorkerInfo{}, "This floor closed"
		}
	}
	provider := ask.provider
	if provider == "" && (ask.model != nil || ask.effort != "") {
		provider = string(f.workers.OfficeDefault().Provider)
	}
	info, e := f.workers.Spawn(workers.Hire{DeskID: desk, By: who, Prompt: ask.prompt, Kind: "agent", Provider: provider, Model: ask.model, Effort: ask.effort, Worktree: worktree})
	if e != "" {
		return info, e
	}
	o.mu.Lock()
	o.toastFloor(f, who+" hired "+info.Name+" with a task", "info")
	o.mu.Unlock()
	return info, ""
}

// scheduledHire runs a scheduled job that's due.
func (o *Office) scheduledHire(j schedule.Job) (string, string) {
	f := o.apiFloor(j.Floor)
	if f == nil {
		return "", "Its floor isn't open"
	}
	ask := hireRequest{prompt: j.Prompt, provider: j.Provider, model: j.Model, effort: protocol.AgentEffort(j.Effort), worktree: j.Worktree}
	who := "The schedule"
	if j.Name != "" {
		who = "The schedule (" + j.Name + ")"
	}
	info, e := o.apiHire(f, ask, who)
	if e != "" {
		o.mu.Lock()
		o.toastFloor(f, "A scheduled job couldn't hire anyone: "+e, "warn")
		o.mu.Unlock()
		return "", e
	}
	return info.Name, ""
}

type apiWorker struct {
	Floor string `json:"floor"`
	workerRow
}

// serveOfficeAPI answers /api/v1/*: floors, workers (list, hire, prompt) and scheduled jobs.
func (o *Office) serveOfficeAPI(w http.ResponseWriter, r *http.Request) {
	send := func(status int, body any) { httpapi.Send(w, status, body) }
	fail := func(status int, text string) { send(status, map[string]string{"error": text}) }
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, httpapi.APIPrefix), "/"), "/")
	var b map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		raw, err := io.ReadAll(io.LimitReader(r.Body, hookBodyLimit+1))
		if err == nil && len(raw) > hookBodyLimit {
			err = errors.New("too large")
		}
		b = map[string]any{}
		if err == nil && len(raw) > 0 {
			err = json.Unmarshal(raw, &b)
		}
		if err != nil {
			fail(http.StatusBadRequest, "Send a JSON object")
			return
		}
	}
	floorOf := func(v any) (*Floor, bool) {
		id, _ := v.(string)
		f := o.apiFloor(strings.TrimSpace(id))
		if f == nil {
			fail(http.StatusNotFound, "No such floor: GET /api/v1/floors lists them")
		}
		return f, f != nil
	}
	switch {
	case len(parts) == 1 && parts[0] == "floors" && r.Method == http.MethodGet:
		type floorRow struct {
			ID        string                   `json:"id"`
			Name      string                   `json:"name"`
			Repo      string                   `json:"repo,omitempty"`
			Providers []protocol.AgentProvider `json:"providers"`
		}
		o.mu.Lock()
		rows := []floorRow{}
		for _, f := range o.floors {
			providers := f.project.AgentProviders
			if providers == nil {
				providers = []protocol.AgentProvider{}
			}
			rows = append(rows, floorRow{f.id, f.def.Name, f.def.Repo, providers})
		}
		o.mu.Unlock()
		send(200, map[string]any{"floors": rows})

	case len(parts) == 1 && parts[0] == "workers" && r.Method == http.MethodGet:
		o.mu.Lock()
		floors := slices.Clone(o.floors)
		o.mu.Unlock()
		want := r.URL.Query().Get("floor")
		rows := []apiWorker{}
		for _, f := range floors {
			if want != "" && f.id != want {
				continue
			}
			view := f.pullsView()
			for _, info := range f.workers.List() {
				rows = append(rows, apiWorker{f.id, rowOf(info, view, "")})
			}
		}
		send(200, map[string]any{"workers": rows})

	case len(parts) == 1 && parts[0] == "workers" && r.Method == http.MethodPost:
		f, ok := floorOf(b["floor"])
		if !ok {
			return
		}
		ask, wrong := readHireRequest(b, f.project.AgentProviders)
		if wrong == "" && ask.issue > 0 {
			wrong = "issue isn't taken here: put the issue in the prompt"
		}
		if wrong != "" {
			fail(http.StatusBadRequest, wrong)
			return
		}
		info, e := o.apiHire(f, ask, "The Office API")
		if e != "" {
			fail(http.StatusBadRequest, e)
			return
		}
		send(200, map[string]any{"worker": apiWorker{f.id, rowOf(info, f.pullsView(), "")}})

	case len(parts) == 3 && parts[0] == "workers" && parts[2] == "prompt" && r.Method == http.MethodPost:
		var f *Floor
		var target protocol.WorkerInfo
		o.mu.Lock()
		floors := slices.Clone(o.floors)
		o.mu.Unlock()
		for _, g := range floors {
			if found, wrong := findWorker(g.workers.List(), parts[1]); wrong == "" {
				f, target = g, found
				break
			}
		}
		if f == nil {
			fail(http.StatusNotFound, "No such worker: GET /api/v1/workers lists them")
			return
		}
		if target.Kind != "agent" {
			fail(http.StatusBadRequest, target.Name+" is a shell, not an agent")
			return
		}
		text := jsTrim(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(str(b["prompt"], 20000)))
		if text == "" {
			fail(http.StatusBadRequest, "Say what to tell it: prompt")
			return
		}
		e := f.workers.Prompt(target.Id, text, "The Office API")
		if e == "Worker is not running" {
			e = f.workers.Resume(target.Id, text)
		}
		if e != "" {
			fail(http.StatusBadRequest, e)
			return
		}
		info, _ := f.workers.Get(target.Id)
		send(200, map[string]any{"worker": apiWorker{f.id, rowOf(info, f.pullsView(), "")}})

	case len(parts) == 1 && parts[0] == "schedules" && r.Method == http.MethodGet:
		send(200, map[string]any{"schedules": o.schedules.List()})

	case len(parts) == 1 && parts[0] == "schedules" && r.Method == http.MethodPost:
		f, ok := floorOf(b["floor"])
		if !ok {
			return
		}
		ask, wrong := readHireRequest(b, f.project.AgentProviders)
		if wrong == "" && ask.issue > 0 {
			wrong = "issue isn't taken here: put the issue in the prompt"
		}
		if wrong == "" && ask.desk != "" {
			wrong = "desk isn't taken here: a scheduled worker sits at the first free desk"
		}
		cron, _ := b["cron"].(string)
		name := jsTrim(str(b["name"], 80))
		if wrong != "" {
			fail(http.StatusBadRequest, wrong)
			return
		}
		floor, _ := b["floor"].(string)
		j, err := o.schedules.Add(schedule.Job{Name: name, Cron: cron, Floor: strings.TrimSpace(floor), Prompt: ask.prompt, Provider: ask.provider, Model: ask.model, Effort: string(ask.effort), Worktree: ask.worktree, By: "The Office API"})
		if err != nil {
			fail(http.StatusBadRequest, err.Error())
			return
		}
		send(200, map[string]any{"schedule": j})

	case len(parts) == 2 && parts[0] == "schedules" && r.Method == http.MethodDelete:
		if !o.schedules.Remove(parts[1]) {
			fail(http.StatusNotFound, "No such scheduled job")
			return
		}
		send(200, map[string]any{"ok": true})

	case len(parts) == 2 && parts[0] == "schedules" && r.Method == http.MethodPatch:
		on, isBool := b["enabled"].(bool)
		if !isBool {
			fail(http.StatusBadRequest, "enabled is true or false")
			return
		}
		j, ok := o.schedules.SetEnabled(parts[1], on)
		if !ok {
			fail(http.StatusNotFound, "No such scheduled job")
			return
		}
		send(200, map[string]any{"schedule": j})

	case len(parts) == 1 && parts[0] == "providers" && r.Method == http.MethodGet:
		var rows []providers.Readiness
		if o.http.Ready != nil {
			rows = o.http.Ready.All()
		}
		send(200, map[string]any{"providers": rows})

	default:
		fail(http.StatusNotFound, "No such call: GET /api/v1/floors, GET /api/v1/providers, GET or POST /api/v1/workers, POST /api/v1/workers/<name or id>/prompt, GET or POST /api/v1/schedules, PATCH or DELETE /api/v1/schedules/<id>")
	}
}
