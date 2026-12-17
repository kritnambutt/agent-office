package office

// The floor's 📋 task queue in the office (src/server/ws/handlers/queue.ts, what src/server/floor.ts
// passes on, and the board agents' /office/queue in src/server/hooks/office-queue.ts).

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/queue"
	"github.com/kritnambutt/agent-office/internal/workers"
)

func init() {
	handle(map[string]handler{
		"queue.add":    queueAdd,
		"queue.remove": queueRemove,
		"queue.move":   queueMove,
		"queue.retry":  queueRetry,
		"queue.clear":  queueClear,
		"queue.limit":  queueLimit,
	})
}

// openQueue opens a floor's queue, which seats workers by itself.
func (o *Office) openQueue(f *Floor) {
	f.queue = queue.Open(queue.Options{
		DataDir: f.def.dataDir(), Workers: f.workers, Worktree: f.project.Branch != nil && *f.project.Branch != "",
		Events: queueEvents{o, f}, HiringPaused: o.ledger.HiringPaused, Room: o.machine.Room,
		WorktreeNote: func() string { return o.prompts.Prompt("queue.worktree", nil) },
	})
}

// queueEvents passes what a floor's queue does on to the people on it, in order, taking the
// office's lock as any message does.
type queueEvents struct {
	o *Office
	f *Floor
}

func (e queueEvents) Update(state protocol.QueueState) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toFloor(e.f, protocol.QueueMsg{T: "queue", State: state}, false)
	// A task's pull request may just have been linked (or merged).
	e.o.sendLandedHome(e.f)
}

func (e queueEvents) Toast(text, level string) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toastFloor(e.f, text, level)
}

func (e queueEvents) Emptied() {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toastFloor(e.f, "📋 The queue is empty: every task is done 🎉", "info")
	e.o.toFloor(e.f, protocol.ServerGongMsg{T: "gong", Why: protocol.GongWhyQueue}, false)
}

func (e queueEvents) ClaimIssue(issue int, owner string) {
	as, why := e.o.ghAs(owner)
	if why != "" {
		e.Toast("Couldn't assign issue #"+strconv.Itoa(issue)+" on GitHub: "+why, "warn")
		return
	}
	go func() {
		if err := e.f.github.Claim(issue, as); err != "" {
			e.Toast("Couldn't assign issue #"+strconv.Itoa(issue)+" on GitHub: "+err, "warn")
		}
	}()
}

func (e queueEvents) RefreshGitHub() { go e.f.github.Refresh() }

func queueAdd(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	provider := ""
	if p, has := msg["provider"]; has && p != nil {
		s, _ := p.(string)
		if !slices.Contains(f.project.AgentProviders, protocol.AgentProvider(s)) {
			o.warn(c, "Unknown agent provider")
			return
		}
		provider = s
	}
	issue := 0
	if n, ok := msg["issue"].(float64); ok && n == math.Trunc(n) && n > 0 && n <= math.MaxInt32 {
		issue = int(n)
	}
	var model *string
	if m, ok := msg["model"]; ok {
		s := str(m, 257)
		model = &s
	}
	var effort protocol.AgentEffort
	if e, ok := msg["effort"].(string); ok && slices.Contains(efforts, e) {
		effort = protocol.AgentEffort(e)
	}
	signIn := provider
	if signIn == "" {
		signIn = string(f.workers.OfficeDefault().Provider)
	}
	// Its worker runs on the sign-ins of whoever queued it, whenever it gets a desk.
	o.withSignIn(c, claudeFor(signIn), func() {
		if err := f.queue.Add(str(msg["prompt"], 20000), who, str(msg["title"], 200), issue, provider, model, effort, c.accountID); err != "" {
			o.warn(c, err)
			return
		}
		what := "a task"
		if issue > 0 {
			what = "issue #" + strconv.Itoa(issue)
		}
		o.toastFloor(f, "📋 "+who+" queued "+what, "info")
	}, nil)
}

func queueRemove(o *Office, c *Client, msg Msg) {
	if f := o.here(c); f != nil {
		o.warn(c, f.queue.Remove(str(msg["taskId"], 32)))
	}
}

func queueMove(o *Office, c *Client, msg Msg) {
	if f := o.floorOf(c); f != nil {
		delta := 1
		if num(msg["delta"]) < 0 {
			delta = -1
		}
		f.queue.Move(str(msg["taskId"], 32), delta)
	}
}

func queueRetry(o *Office, c *Client, msg Msg) {
	if f := o.here(c); f != nil {
		o.warn(c, f.queue.Retry(str(msg["taskId"], 32)))
	}
}

func queueClear(o *Office, c *Client, _ Msg) {
	if f := o.floorOf(c); f != nil {
		f.queue.Clear()
	}
}

func queueLimit(o *Office, c *Client, msg Msg) {
	if f := o.floorOf(c); f != nil {
		f.queue.SetLimit(num(msg["maxWorkers"]))
	}
}

// queueRow is a task as a board agent sees it.
type queueRow struct {
	ID      string                `json:"id"`
	Title   string                `json:"title"`
	Status  protocol.TaskStatus   `json:"status"`
	Outcome *string               `json:"outcome,omitempty"`
	Issue   *float64              `json:"issue,omitempty"`
	AddedBy string                `json:"addedBy"`
	Worker  *string               `json:"worker,omitempty"`
	Branch  *string               `json:"branch,omitempty"`
	Pr      *protocol.QueueTaskPr `json:"pr,omitempty"`
	Error   *string               `json:"error,omitempty"`
}

// serveOfficeQueue answers /office/queue, for the board agents: GET lists the queue, POST adds a
// task, DELETE with ?task= takes a waiting one off. The agent's own hook token says who's asking.
func (o *Office) serveOfficeQueue(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, body []byte) { hookReply(w, status, string(body)) }
	id := r.URL.Query().Get("worker")
	token := bearer.ReplaceAllString(r.Header.Get("Authorization"), "")
	o.mu.Lock()
	f := o.workerFloor(id)
	o.mu.Unlock()
	var agent protocol.WorkerInfo
	ok := false
	if f != nil {
		agent, ok = f.workers.Authenticate(id, token)
	}
	if !ok {
		reply(http.StatusUnauthorized, errorBody("Send your own AGENT_OFFICE_WORKER_ID as ?worker= and AGENT_OFFICE_HOOK_TOKEN as the bearer token"))
		return
	}
	if seat, _ := workers.SeatByID(agent.DeskId); seat.Station == "" {
		reply(http.StatusForbidden, errorBody("Only the agents standing by the boards can use the queue"))
		return
	}
	view := func() []byte {
		q := f.queue.State()
		rows := make([]queueRow, len(q.Tasks))
		for i, t := range q.Tasks {
			rows[i] = queueRow{t.Id, t.Title, t.Status, t.Outcome, t.Issue, t.AddedBy, t.WorkerName, t.Branch, t.Pr, t.Error}
		}
		return encode(struct {
			MaxWorkers float64    `json:"maxWorkers"`
			Tasks      []queueRow `json:"tasks"`
		}{q.MaxWorkers, rows})
	}
	switch r.Method {
	case http.MethodGet:
		reply(http.StatusOK, view())
		return
	case http.MethodDelete:
		if err := f.queue.Remove(r.URL.Query().Get("task")); err != "" {
			reply(http.StatusBadRequest, errorBody(err))
		} else {
			reply(http.StatusOK, view())
		}
		return
	case http.MethodPost:
	default:
		reply(http.StatusMethodNotAllowed, errorBody("GET, POST or DELETE"))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, hookBodyLimit+1))
	var body map[string]any
	if err != nil || len(raw) > hookBodyLimit || json.Unmarshal(raw, &body) != nil {
		reply(http.StatusBadRequest, errorBody(`Send JSON: {"title": "…", "prompt": "…", "issue": 12}`))
		return
	}
	issue := 0
	if n, ok := body["issue"].(float64); ok && n == math.Trunc(n) && n > 0 && n <= math.MaxInt32 {
		issue = int(n)
	}
	if err := f.queue.Add(str(body["prompt"], 20000), agent.Name, str(body["title"], 200), issue, "", nil, "", f.workers.OwnerOf(agent.Id)); err != "" {
		reply(http.StatusBadRequest, errorBody(err))
		return
	}
	tasks := f.queue.State().Tasks
	task := tasks[len(tasks)-1]
	what := "“" + task.Title + "”"
	if issue > 0 {
		what = "issue #" + strconv.Itoa(issue)
	}
	o.mu.Lock()
	o.toastFloor(f, "📋 The "+agent.Name+" queued "+what, "info")
	o.mu.Unlock()
	reply(http.StatusOK, encode(struct {
		Ok   bool `json:"ok"`
		Task struct {
			ID     string              `json:"id"`
			Title  string              `json:"title"`
			Status protocol.TaskStatus `json:"status"`
		} `json:"task"`
	}{Ok: true, Task: struct {
		ID     string              `json:"id"`
		Title  string              `json:"title"`
		Status protocol.TaskStatus `json:"status"`
	}{task.Id, task.Title, task.Status}}))
}
