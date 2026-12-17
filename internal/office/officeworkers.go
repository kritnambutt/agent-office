package office

// The floor's workers, for the agents working in it (src/server/hooks/office-workers.ts and
// src/server/office-workers.ts): what `agent-office office-workers` and its MCP server
// (internal/officeworkers) get from /office/workers on the hook server. GET lists them, POST hires
// one, POST /home sends some home, POST /tell types a prompt to one. The worker's own hook token says
// who's asking, and the floor hears who did what, as from anyone.
// POST /pr says which pull request is a worker's.

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/workers"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

// rowLine is how long a task or activity line gets.
const rowLine = 160

var (
	spaces    = regexp.MustCompile(`[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+`)
	shellMark = regexp.MustCompile(`[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]*🐚$`)
	cleanups  = []string{"auto", "keep", "worktree", "all"}
)

func units(s string) int { return len(utf16.Encode([]rune(s))) }

// clipLine is s on one line, cut to rowLine.
func clipLine(s string) string {
	t := jsTrim(spaces.ReplaceAllString(s, " "))
	if units(t) > rowLine {
		return string(utf16.Decode(utf16.Encode([]rune(t))[:rowLine-1])) + "…"
	}
	return t
}

// workerRow is one worker as an agent sees it: enough to pick the ones to send home, and say why.
type workerRow struct {
	ID       string                `json:"id"`
	Name     string                `json:"name"`
	Kind     protocol.WorkerKind   `json:"kind"`
	Provider string                `json:"provider,omitempty"`
	Model    string                `json:"model,omitempty"`
	Desk     string                `json:"desk"`
	Status   protocol.WorkerStatus `json:"status"`
	Board    string                `json:"board,omitempty"`
	Meeting  bool                  `json:"meeting,omitempty"`
	You      bool                  `json:"you,omitempty"`
	Task     string                `json:"task,omitempty"`
	Activity string                `json:"activity,omitempty"`
	HiredBy  string                `json:"hiredBy"`
	HiredAt  string                `json:"hiredAt"`
	Viewers  []string              `json:"viewers,omitempty"`
	Worktree *rowWorktree          `json:"worktree,omitempty"`
	Repos    []rowRepo             `json:"repos,omitempty"`
	Pr       *rowPr                `json:"pr,omitempty"`
	Merged   bool                  `json:"merged"`
	Staying  string                `json:"staying,omitempty"`
}

type rowWorktree struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Deleted bool   `json:"deleted,omitempty"`
}

type rowRepo struct {
	Name   string  `json:"name"`
	Branch string  `json:"branch"`
	Pr     float64 `json:"pr,omitempty"`
}

type rowPr struct {
	Number float64 `json:"number"`
	State  string  `json:"state"`
	Title  string  `json:"title,omitempty"`
	URL    string  `json:"url,omitempty"`
}

// pullsView is what a floor knows about its workers' pull requests.
type pullsView struct {
	pulls []protocol.GhPull
	tasks []protocol.QueueTask
}

func (f *Floor) pullsView() pullsView {
	return pullsView{f.github.Pulls().Items, f.queue.State().Tasks}
}

func rowOf(w protocol.WorkerInfo, view pullsView, me string) workerRow {
	seat, _ := workers.SeatByID(w.DeskId)
	r := workerRow{ID: w.Id, Name: w.Name, Kind: w.Kind, Desk: w.DeskId, Status: w.Status, Meeting: w.Meeting != nil, You: w.Id == me,
		HiredBy: w.CreatedBy, HiredAt: time.UnixMilli(int64(w.CreatedAt)).UTC().Format("2006-01-02T15:04:05.000Z"), Viewers: w.Viewers}
	if w.Provider != nil {
		r.Provider = string(*w.Provider)
	}
	if w.Model != nil {
		r.Model = *w.Model
	}
	if seat.Label != "" {
		r.Desk = seat.Label
	}
	if seat.Station != "" {
		r.Board = workers.StationAgentName(seat.Station)
	}
	if w.Task != nil {
		r.Task = clipLine(w.Task.Name + ": " + w.Task.Summary)
	} else if w.Prompt != nil {
		r.Task = clipLine(*w.Prompt)
	}
	if w.Activity != nil {
		r.Activity = clipLine(*w.Activity)
	}
	if w.Worktree != nil {
		r.Worktree = &rowWorktree{w.Worktree.Path, w.Worktree.Branch, w.Lost != nil}
	}
	for _, repo := range w.Repos {
		rr := rowRepo{Name: repo.Name, Branch: repo.Branch}
		if repo.Pr != nil {
			rr.Pr = repo.Pr.Number
		}
		r.Repos = append(r.Repos, rr)
	}
	if state, n, ok := workerPr(w, view.pulls, view.tasks); ok {
		r.Pr = &rowPr{Number: float64(n), State: state}
		for _, p := range view.pulls {
			if int(p.Number) == n {
				r.Pr.Title, r.Pr.URL = p.Title, p.Url
				break
			}
		}
	}
	if _, _, landed := landedWork(w, view.pulls, view.tasks); landed {
		r.Merged, r.Staying = true, notLeaving(w)
	}
	return r
}

// findWorker is the worker key names: its id, or its name in any case (a shell's without the 🐚);
// else what's wrong, saying who there is.
func findWorker(list []protocol.WorkerInfo, key string) (protocol.WorkerInfo, string) {
	k := jsTrim(key)
	if k == "" {
		return protocol.WorkerInfo{}, "Say which worker: its name or id"
	}
	for _, w := range list {
		if w.Id == k {
			return w, ""
		}
	}
	plain := func(name string) string { return strings.ToLower(jsTrim(shellMark.ReplaceAllString(name, ""))) }
	var named []protocol.WorkerInfo
	for _, w := range list {
		if plain(w.Name) == plain(k) {
			named = append(named, w)
		}
	}
	switch {
	case len(named) == 1:
		return named[0], ""
	case len(named) > 1:
		ids := make([]string, len(named))
		for i, w := range named {
			ids[i] = w.Id
		}
		return protocol.WorkerInfo{}, "More than one worker is called " + k + ": use an id (" + strings.Join(ids, ", ") + ")"
	case len(list) == 0:
		return protocol.WorkerInfo{}, "No worker here is called " + k + " (nobody is at a desk)"
	}
	names := make([]string, len(list))
	for i, w := range list {
		names[i] = w.Name
	}
	return protocol.WorkerInfo{}, "No worker here is called " + k + " (there's " + strings.Join(names, ", ") + ")"
}

type workersAnswer struct {
	Floor struct {
		ID     string  `json:"id"`
		Name   string  `json:"name"`
		Repo   string  `json:"repo,omitempty"`
		Branch *string `json:"branch,omitzero"`
	} `json:"floor"`
	You             string                   `json:"you"`
	LeaveOnMerge    bool                     `json:"leaveOnMerge"`
	Providers       []protocol.AgentProvider `json:"providers"`
	DefaultProvider string                   `json:"defaultProvider"`
	FreeDesk        *string                  `json:"freeDesk"`
	Workers         []workerRow              `json:"workers"`
}

type homeOutcome struct {
	Worker  string `json:"worker"`
	ID      string `json:"id,omitempty"`
	Went    bool   `json:"went,omitempty"`
	Note    string `json:"note,omitempty"`
	Error   string `json:"error,omitempty"`
	Skipped string `json:"skipped,omitempty"`
}

type workerAnswer struct {
	Ok     bool       `json:"ok"`
	Worker *workerRow `json:"worker"`
}

func errorBody(text string) []byte { return encode(map[string]string{"error": text}) }

// serveOfficeWorkers answers /office/workers and what's under it.
func (o *Office) serveOfficeWorkers(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, body []byte) { hookReply(w, status, string(body)) }
	id := r.URL.Query().Get("worker")
	token := bearer.ReplaceAllString(r.Header.Get("Authorization"), "")
	o.mu.Lock()
	f := o.workerFloor(id)
	o.mu.Unlock()
	var me protocol.WorkerInfo
	ok := false
	if f != nil {
		me, ok = f.workers.Authenticate(id, token)
	}
	if !ok {
		reply(http.StatusUnauthorized, errorBody("Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"))
		return
	}
	who := me.Name
	toast := func(text, level string) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.toastFloor(f, text, level)
	}
	row := func(id string) *workerRow {
		info, ok := f.workers.Get(id)
		if !ok {
			return nil
		}
		r := rowOf(info, f.pullsView(), me.Id)
		return &r
	}
	action := strings.TrimPrefix(r.URL.Path, "/office/workers")
	if r.Method == http.MethodGet && action == "" {
		var a workersAnswer
		a.Floor.ID, a.Floor.Name, a.Floor.Repo, a.Floor.Branch = f.id, f.def.Name, f.def.Repo, f.project.Branch
		a.You, a.Providers, a.DefaultProvider = me.Id, f.project.AgentProviders, string(f.workers.OfficeDefault().Provider)
		a.LeaveOnMerge = o.leaveOnMerge.On()
		if a.Providers == nil {
			a.Providers = []protocol.AgentProvider{}
		}
		if seat, ok := f.workers.FreeSeat(); ok {
			a.FreeDesk = &seat.ID
		}
		a.Workers = []workerRow{}
		view := f.pullsView()
		for _, info := range f.workers.List() {
			a.Workers = append(a.Workers, rowOf(info, view, me.Id))
		}
		reply(http.StatusOK, encode(a))
		return
	}
	if r.Method != http.MethodPost || !slices.Contains([]string{"", "/home", "/tell", "/pr"}, action) {
		reply(http.StatusMethodNotAllowed, errorBody("GET /office/workers, or POST to /office/workers, /office/workers/home, /office/workers/tell or /office/workers/pr"))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, hookBodyLimit+1))
	if err == nil && len(raw) > hookBodyLimit {
		err = errors.New("too large")
	}
	var body any = map[string]any{}
	if err == nil && len(raw) > 0 {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil {
		reply(http.StatusBadRequest, errorBody("Send JSON"))
		return
	}
	b, _ := body.(map[string]any)

	switch action {
	case "/home":
		ask, wrong := readHomeRequest(b)
		if wrong != "" {
			reply(http.StatusBadRequest, errorBody(wrong))
			return
		}
		results := []homeOutcome{}
		type going struct {
			w   protocol.WorkerInfo
			why string
		}
		var gos []going
		if ask.merged {
			view := f.pullsView()
			for _, w := range f.workers.List() {
				pr, _, landed := landedWork(w, view.pulls, view.tasks)
				if !landed {
					continue
				}
				why := "PR #" + strconv.Itoa(pr) + " merged"
				staying := notLeaving(w)
				if w.Id == me.Id {
					staying = "that's you"
				}
				if staying != "" {
					results = append(results, homeOutcome{Worker: w.Name, ID: w.Id, Skipped: why + ", but it's " + staying})
				} else {
					gos = append(gos, going{w, why})
				}
			}
		} else {
			for _, key := range ask.workers {
				w, wrong := findWorker(f.workers.List(), key)
				switch {
				case wrong != "":
					results = append(results, homeOutcome{Worker: key, Error: wrong})
				case w.Id == me.Id:
					results = append(results, homeOutcome{Worker: w.Name, ID: w.Id, Error: "That's you: someone else has to send you home"})
				case !slices.ContainsFunc(gos, func(g going) bool { return g.w.Id == w.Id }):
					gos = append(gos, going{w: w})
				}
			}
		}
		for _, g := range gos {
			w := g.w
			if _, still := f.workers.Get(w.Id); !still {
				results = append(results, homeOutcome{Worker: w.Name, ID: w.Id, Skipped: "it had already gone"})
				continue
			}
			if g.why != "" {
				toast("🏠 "+who+" sent "+w.Name+" home: "+g.why, "info")
			} else {
				toast(who+" sent "+w.Name+" home", "info")
			}
			// What its merged pull request delivered isn't work its worktree would lose.
			_, landed, _ := f.landed(w)
			gone, _ := f.workers.Kill(w.Id)
			// One at a time: git takes a lock on the repository's refs to delete a branch.
			note, err := f.workers.SendHome(gone, worktrees.Cleanup(ask.cleanup), landed)
			if note != "" {
				toast(note, "info")
			}
			if err != "" {
				toast(err, "warn")
			}
			results = append(results, homeOutcome{Worker: w.Name, ID: w.Id, Went: true, Note: note, Error: err})
		}
		reply(http.StatusOK, encode(struct {
			Results []homeOutcome `json:"results"`
		}{results}))

	case "/tell":
		w, wrong := findWorker(f.workers.List(), str(b["worker"], 64))
		switch {
		case wrong != "":
			reply(http.StatusNotFound, errorBody(wrong))
			return
		case w.Id == me.Id:
			reply(http.StatusBadRequest, errorBody("That's you"))
			return
		case w.Kind != "agent":
			// A shell would run it as a command, in someone's terminal.
			reply(http.StatusBadRequest, errorBody(w.Name+" is a shell, not an agent"))
			return
		}
		text := jsTrim(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(str(b["prompt"], 20000)))
		if text == "" {
			reply(http.StatusBadRequest, errorBody("Say what to tell it: prompt"))
			return
		}
		e := f.workers.Prompt(w.Id, text, who)
		// Stopped or asleep: it wakes up with this as its next message.
		if e == "Worker is not running" {
			e = f.workers.Resume(w.Id, text)
		}
		if e != "" {
			reply(http.StatusBadRequest, errorBody(e))
			return
		}
		reply(http.StatusOK, encode(workerAnswer{true, row(w.Id)}))

	case "/pr":
		ask, wrong := readPrRequest(b)
		if wrong != "" {
			reply(http.StatusBadRequest, errorBody(wrong))
			return
		}
		w := me
		if ask.worker != "" {
			if w, wrong = findWorker(f.workers.List(), ask.worker); wrong != "" {
				reply(http.StatusNotFound, errorBody(wrong))
				return
			}
		}
		if w.Kind != "agent" {
			reply(http.StatusBadRequest, errorBody(w.Name+" is a shell, not an agent"))
			return
		}
		var pr *protocol.WorkerInfoPr
		if ask.pr > 0 {
			if pr, wrong = o.pullOf(f, ask.pr, ask.repo); wrong != "" {
				reply(http.StatusBadRequest, errorBody(wrong))
				return
			}
		}
		if e := f.workers.LinkPr(w.Id, pr); e != "" {
			reply(http.StatusNotFound, errorBody(e))
			return
		}
		whose := w.Name + "'s"
		if w.Id == me.Id {
			whose = "its own"
		}
		if pr != nil {
			toast(who+" said PR #"+strconv.Itoa(ask.pr)+" is "+whose, "info")
		} else if w.Id == me.Id {
			toast(who+" said it has no pull request", "info")
		} else {
			toast(who+" said "+w.Name+" has no pull request", "info")
		}
		reply(http.StatusOK, encode(workerAnswer{true, row(w.Id)}))

	default:
		ask, wrong := readHireRequest(b, f.project.AgentProviders)
		if wrong != "" {
			reply(http.StatusBadRequest, errorBody(wrong))
			return
		}
		desk := ask.desk
		if desk == "" {
			seat, ok := f.workers.FreeSeat()
			if !ok {
				reply(http.StatusConflict, errorBody("Every desk and bean bag is taken: send someone home first"))
				return
			}
			desk = seat.ID
		}
		// A worktree of its own unless it says otherwise, on a floor whose project is a git checkout.
		worktree := f.project.Branch != nil && *f.project.Branch != ""
		if ask.worktree != nil {
			worktree = *ask.worktree
		}
		// Its worktree starts from what's on GitHub now, like one hired from a desk.
		if worktree {
			f.workers.Trees().Fetch()
			o.mu.Lock()
			open := slices.Contains(o.floors, f)
			o.mu.Unlock()
			if !open {
				reply(http.StatusGone, errorBody("This floor closed"))
				return
			}
		}
		// A model or effort is the office's default worker's unless it says whose.
		provider := ask.provider
		if provider == "" && (ask.model != nil || ask.effort != "") {
			provider = string(f.workers.OfficeDefault().Provider)
		}
		// It runs as whoever the asking worker runs as.
		owner := f.workers.OwnerOf(me.Id)
		info, e := f.workers.Spawn(workers.Hire{DeskID: desk, By: who, Prompt: ask.prompt, Kind: "agent", Provider: provider, Model: ask.model, Effort: ask.effort, Worktree: worktree, Owner: owner})
		if e != "" {
			reply(http.StatusBadRequest, errorBody(e))
			return
		}
		if ask.issue > 0 {
			n := strconv.FormatInt(ask.issue, 10)
			toast(who+" hired "+info.Name+" for issue #"+n, "info")
			f.queue.DropIssue(int(ask.issue))
			as, why := o.ghAs(owner)
			if why != "" {
				toast("Couldn't assign issue #"+n+" on GitHub: "+why, "warn")
			} else {
				go func() {
					if e := f.github.Claim(int(ask.issue), as); e != "" {
						toast("Couldn't assign issue #"+n+" on GitHub: "+e, "warn")
					}
				}()
			}
		} else {
			toast(who+" hired "+info.Name+" with a task", "info")
		}
		reply(http.StatusOK, encode(workerAnswer{true, row(info.Id)}))
	}
}

type homeRequest struct {
	workers []string
	merged  bool
	// cleanup is what becomes of their worktrees and branches, "" for auto: they go unless they
	// hold work.
	cleanup string
}

// readHomeRequest is a request to send workers home, or what's wrong with it.
func readHomeRequest(b map[string]any) (homeRequest, string) {
	list, has := b["workers"]
	if !has || list == nil {
		list = []any{}
		if one, has := b["worker"]; has {
			list = []any{one}
		}
	}
	items, isList := list.([]any)
	if !isList || slices.ContainsFunc(items, func(x any) bool { _, s := x.(string); return !s }) {
		return homeRequest{}, "workers is a list of worker names or ids"
	}
	var ask homeRequest
	for _, x := range items {
		if k := jsTrim(x.(string)); k != "" && !slices.Contains(ask.workers, k) {
			ask.workers = append(ask.workers, k)
		}
	}
	ask.merged = b["merged"] == true
	switch {
	case len(ask.workers) == 0 && !ask.merged:
		return ask, "Say who: workers (names or ids), or merged: true for every worker whose pull request merged"
	case len(ask.workers) > 0 && ask.merged:
		return ask, "Give workers or merged: true, not both"
	case len(ask.workers) > 64:
		return ask, "At most 64 workers at a time"
	}
	if c, has := b["cleanup"]; has {
		s, _ := c.(string)
		if !slices.Contains(cleanups, s) {
			return ask, "cleanup is one of " + strings.Join(cleanups, ", ")
		}
		if s != "auto" {
			ask.cleanup = s
		}
	}
	return ask, ""
}

type hireRequest struct {
	prompt, provider, desk string
	model                  *string
	effort                 protocol.AgentEffort
	worktree               *bool
	issue                  int64
}

// readHireRequest is a request to hire a worker, or what's wrong with it.
func readHireRequest(b map[string]any, providers []protocol.AgentProvider) (hireRequest, string) {
	var ask hireRequest
	if p, ok := b["prompt"].(string); ok {
		ask.prompt = jsTrim(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(p))
	}
	if ask.prompt == "" {
		return ask, "Give the new worker its task: prompt"
	}
	if units(ask.prompt) > 20000 {
		return ask, "The prompt is over 20000 characters"
	}
	if p, has := b["provider"]; has {
		s, _ := p.(string)
		if !slices.Contains(providers, protocol.AgentProvider(s)) {
			names := make([]string, len(providers))
			for i, p := range providers {
				names[i] = string(p)
			}
			return ask, "provider is one of " + strings.Join(names, ", ")
		}
		ask.provider = s
	}
	if m, has := b["model"]; has {
		s, ok := m.(string)
		if !ok || jsTrim(s) == "" || units(s) > 200 {
			return ask, "model is a model name"
		}
		t := jsTrim(s)
		ask.model = &t
	}
	if e, has := b["effort"]; has {
		s, _ := e.(string)
		if !slices.Contains(efforts, s) {
			return ask, "effort is one of low, medium, high, xhigh, max"
		}
		ask.effort = protocol.AgentEffort(s)
	}
	if v, has := b["worktree"]; has {
		t, ok := v.(bool)
		if !ok {
			return ask, "worktree is true or false"
		}
		ask.worktree = &t
	}
	// Board kiosks and the meeting table seat their own.
	if d, has := b["desk"]; has {
		s, _ := d.(string)
		seat, ok := workers.SeatByID(s)
		if !ok || seat.Station != "" || seat.Room {
			return ask, "desk is a desk or bean bag's id, like desk-3"
		}
		ask.desk = s
	}
	if v, has := b["issue"]; has {
		n, ok := v.(float64)
		if !ok || n != math.Trunc(n) || n < 1 || n > 1<<53-1 {
			return ask, "issue is an issue number"
		}
		ask.issue = int64(n)
	}
	return ask, ""
}
