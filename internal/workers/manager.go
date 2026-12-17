// Package workers runs a floor's workers: agents and shells hired at its desks, each in a terminal
// of its own that the office mirrors for everyone.
//
// This is the core of it: hiring, the terminal and its screen, typing and prompting, sending home,
// and keeping every worker across a restart of the office, through the PTY host. What each agent
// CLI needs beyond its command line (its hooks, settings and usage) comes with the providers.
package workers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	mrand "math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/custom"
	"github.com/kritnambutt/hive-deck/internal/dsh"
	"github.com/kritnambutt/hive-deck/internal/events"
	"github.com/kritnambutt/hive-deck/internal/guard"
	"github.com/kritnambutt/hive-deck/internal/prompts"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/providers"
	"github.com/kritnambutt/hive-deck/internal/pty"
	"github.com/kritnambutt/hive-deck/internal/savings"
	"github.com/kritnambutt/hive-deck/internal/serial"
	"github.com/kritnambutt/hive-deck/internal/shared"
	"github.com/kritnambutt/hive-deck/internal/squeeze"
	"github.com/kritnambutt/hive-deck/internal/usage"
	"github.com/kritnambutt/hive-deck/internal/worktrees"
)

const (
	screenInterval = 250 * time.Millisecond
	// How often each screen is sent whole, since diffs can be dropped for slow clients.
	keyframeEvery = 8 * time.Second
	// How often a steady typist's "last typed" time is refreshed for everyone.
	typedRefresh = 15 * time.Second
	// Claude says it's up with its SessionStart hook: still quiet after this, it's waiting on a person.
	bootWait = 12 * time.Second
	// How many of a worker's latest prompts the task namer sees.
	taskPrompts = 5
)

// CarryOnPrompt is what a worker cut off mid-turn by a restart is resumed with.
const CarryOnPrompt = "continue — the office restarted and interrupted you. Pick up where you left off; if you were waiting on an answer or a permission, ask again."

// Events is what the manager tells the office.
type Events interface {
	Update(info protocol.WorkerInfo)
	// Remove: it's gone (sent home), and what it was as it went.
	Remove(id string, info protocol.WorkerInfo)
	// Data is terminal output for the people who have it open.
	Data(id, data string, viewers []string)
	Screen(id string, f *pty.Frame)
	Toast(text, level string)
}

// Options are a floor's workers' settings.
type Options struct {
	Dir       string // the floor's checkout
	DataDir   string // its .agent-office folder
	AgentCmd  string
	AgentArgs []string
	// The provider --agent is (configuredProvider).
	DefaultProvider string
	// Prompts are the office's prompts and default worker as ⚙️ Settings has them; nil for the defaults.
	Prompts *prompts.Store
	// Gh runs the GitHub CLI for a worker's pull request (pr.go); nil is the one on the PATH.
	Gh func(args []string, dir string, timeout time.Duration, env []string) (string, error)
	// Customize is the rules, skills and MCP servers an agent gets as it starts (internal/custom);
	// nil for none.
	Customize func() custom.Set
	// CodeTools is whether new sessions get the office's code tools (internal/code); nil is yes.
	CodeTools func() bool
	// Hands is whether new sessions get the computer-use tools (internal/hands); nil is no. Only a
	// worker on the machine owner's own sign-ins gets them, never one run as someone else.
	Hands func() bool
	// Web is whether new sessions get the web tools (internal/webtools); nil is no. WebCookies is the
	// browser their downloads take cookies from, given only to the machine owner's own workers.
	Web        func() bool
	WebCookies func() string
	// Browser is whether the owner's new sessions get the browser tools (internal/chrome): the
	// browser keeps the owner's sign-ins, so never a worker run as someone else.
	Browser func() bool
	Events  Events
	// How many rows the floor's back office is built out.
	Wing func() int
	// Full says why the office can't take another worker (it's at its worker limit), if it can't.
	Full func() string
	// Runs the terminals: nil for a new one on DataDir.
	Host *pty.Client
	// Exe is the office's own binary, which agents' hooks run: the running one when "".
	Exe string
	// HookURL is where the office's hook server listens, for its agents' hooks to report to.
	HookURL string
	// DshProfile is the DSH profile a DeepSeek Harness worker boots ("acp" when "").
	DshProfile string
	// Ledger books what the workers spend, and can pause hiring: nil for none.
	Ledger Ledger
	// Guard is the rules a tool call is checked against before it runs: nil for none.
	Guard *guard.Rules
	// SignedOut is why provider's CLI can't start a worker on the office's own sign-in, "" when it
	// can or that isn't known: nil checks nothing.
	SignedOut func(provider string) string
	// RunAs is everyone's own sign-ins, for workers hired by an account: nil runs every worker on
	// the office's own.
	RunAs RunAs
}

// RunAs is everyone's own Claude and GitHub sign-ins (internal/signins).
type RunAs interface {
	// ClaudeReady says whether the account has a Claude sign-in its workers can start on.
	ClaudeReady(owner string) bool
	// Why is what to tell the account when it hasn't.
	Why(which string) string
	// Apply puts the account's sign-ins in place of the office's in env; dirs are where the worker starts.
	Apply(owner string, env map[string]string, dirs []string, only string) map[string]string
}

type viewer struct{ id, name string }

type worker struct {
	// reading is its run of file reads and searches, for the nudge toward the code tools.
	reading reading
	info    protocol.WorkerInfo
	proc    pty.Proc
	// acp is its ACP connection, for a provider that runs over ACP instead of in a terminal (DSH):
	// the office draws what it says on screen itself.
	acp         *dsh.Session
	screen      *pty.Screen
	viewers     []viewer
	dirty       bool
	lastLines   []string
	keyframeAt  time.Time
	busy        bool
	hookToken   string
	bootBlocked bool
	prompts     []string
	taskEpoch   int
	// Its terminal in the host as of the last save, to pick back up after a restart.
	saved *savedPty
	// Its process went away mid-turn: its next start carries on (CarryOnPrompt).
	interrupted bool
	// What it was saved with that this office doesn't use yet, to save again as it was.
	extra map[string]json.RawMessage
	// A first message its start couldn't put on its command line, typed in once it's up.
	pendingPrompt string
	// Where this run's output starts on its screen: only that can say it's stuck on a login.
	fresh pty.Mark
	// When it last stopped needing input (ms): a permission prompt right after is the late one
	// for what was just answered.
	leftNeedsInputAt float64
	// Test runs and builds that have failed in a row (actions.FailsToDespair).
	failStreak int
	// Its latest tool calls, for naming its task, and how many since it was last named, when.
	tools           []string
	toolsSinceNamed int
	namedAt         time.Time
	// Its provider's own state, for its hooks (newHookState), and what goes on inside its session.
	hookState any
	inside    inside
	// Its usage tracker (usage.go), and a read of it still to come.
	tracker   *usage.Tracker
	scanTimer *time.Timer
	// agy is an Antigravity CLI worker's: what its conversations' transcripts add up to.
	agy *usage.AgyTracker
	// Its worktree is being put back (Rebuild).
	rebuilding bool
}

// Manager is a floor's workers.
type Manager struct {
	o         Options
	agentPath string
	host      *pty.Client
	namer     *namer
	statePath string

	mu       sync.Mutex
	workers  map[string]*worker
	order    []string // hiring order, as the Node office's Map keeps it
	closing  bool
	stopping bool
	// Saved for the last time: a late answer from the namer mustn't write over the next office's file.
	shut   bool
	stop   chan struct{}
	events *serial.Queue
	// What each provider set up on this floor (providers.Adapter.Prepare).
	setups map[string]any
	// Where the office's commands are (office-workers), for the workers' PATH; "" for none.
	officeBin string
	// squeezes: Claude Code's plain commands that a filter is for go through squeeze (guard).
	squeezes bool
	// shims is the folder of squeeze.Shims every other agent has first on its PATH, or "".
	shims string
	// journal is the floor's event log (events/ in its data folder).
	journal *events.Store
	// home is the user's home folder, which agy keeps its transcripts under.
	home string
	// trees is the git plumbing for the workers' worktrees.
	trees *worktrees.Trees
	// origin is owner/name of the floor's project on GitHub, looked up once (pr.go).
	originOnce sync.Once
	origin     string
}

// New opens a floor's workers, with those saved in workers.json back at their desks, offline until
// Start.
func New(o Options) *Manager {
	if o.Wing == nil {
		o.Wing = func() int { return 0 }
	}
	if o.DefaultProvider == "" {
		o.DefaultProvider = "claude"
	}
	m := &Manager{o: o, workers: map[string]*worker{}, statePath: filepath.Join(o.DataDir, "workers.json"), stop: make(chan struct{})}
	m.events = serial.New()
	m.journal = events.Open(filepath.Join(o.DataDir, "events"))
	m.home, _ = os.UserHomeDir()
	m.trees = worktrees.New(o.Dir, o.DataDir)
	m.agentPath = resolve(o.AgentCmd)
	if o.Exe == "" {
		o.Exe, _ = os.Executable()
		m.o.Exe = o.Exe
	}
	m.setups = map[string]any{}
	for _, a := range providers.All() {
		if a.Prepare != nil {
			// The office's MCP server and commands call its hook server: none, no MCP server.
			m.setups[a.ID] = a.Prepare(providers.Floor{DataDir: o.DataDir, Exe: o.Exe, DshProfile: o.DshProfile, MCP: o.HookURL != ""})
		}
	}
	if o.HookURL != "" {
		m.officeBin = providers.WriteOfficeCommands(o.DataDir, o.Exe)
		m.squeezes = m.officeBin != "" && os.Getenv("AGENT_OFFICE_SQUEEZE") != "off"
		if m.squeezes {
			m.shims = squeeze.WriteShims(filepath.Join(o.DataDir, "shims"), o.Exe, filepath.Join(o.DataDir, "squeeze"))
		}
	}
	m.host = o.Host
	if m.host == nil {
		m.host = pty.NewClient(o.DataDir, func() {
			m.emit(func(e Events) { e.Toast("The workers' terminal host stopped — resuming them", "warn") })
		})
	}
	// Tasks are named by Claude Code, the office's own --agent when that's it.
	claude := m.agentPath
	if o.DefaultProvider != "claude" {
		claude = resolve("claude")
	}
	m.namer = newNamer(claude, childEnv(), func() string { return m.o.Prompts.Prompt("office.namer", nil) }, m.named)
	m.restore()
	m.pruneDrops()
	go m.flushLoop()
	go m.watchLoop()
	return m
}

// Start picks every worker whose terminal outlived the last office back up where it is, and
// starts the rest. Call once, before anyone can walk in.
func (m *Manager) Start() {
	m.host.Connect()
	m.mu.Lock()
	ws := m.list()
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, w := range ws {
		m.mu.Lock()
		saved := w.saved
		w.saved = nil
		m.mu.Unlock()
		if saved == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a := m.host.Attach(saved.ID); a != nil {
				m.mu.Lock()
				m.adopt(w, a, saved)
				m.mu.Unlock()
			}
		}()
	}
	wg.Wait()
	// Terminals nobody saved a claim on (their worker was sent home as the office went down).
	m.host.KillUnclaimed()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.list() {
		// Whoever's worktree was deleted while the office was down stays asleep, marked lost, rather
		// than failing to start.
		if !isRunning(w) && !m.checkLost(w, true) {
			m.resume(w, "")
		}
	}
	// It may have switched branches while the office was down, its terminal still going.
	for _, w := range m.list() {
		m.syncBranch(w)
	}
}

// running says whether a worker's program is running: in a terminal, or over ACP.
func isRunning(w *worker) bool { return w.proc != nil || w.acp != nil }

// Shutdown stops the workers: keep leaves their terminals running in the host for the next office
// (a restart), else they end with it.
func (m *Manager) Shutdown(keep bool) {
	m.mu.Lock()
	m.closing = true
	m.stopping = !keep
	close(m.stop)
	for _, w := range m.list() {
		// An ACP child can't outlive the office the way a hosted terminal can: its session closes
		// quietly, and the next office resumes it.
		if w.acp != nil {
			w.acp.Close()
			w.acp = nil
		}
		if keep && w.proc != nil && w.proc.ID() != "" {
			continue
		}
		if keep && midTurn(w) {
			w.interrupted = true
		}
		if proc := w.proc; proc != nil {
			w.proc = nil // ignore the exit callback after shutdown kills this terminal
			proc.Kill()
			m.exited(w)
		}
	}
	m.persist()
	m.shut = true
	m.mu.Unlock()
	if keep {
		m.host.Detach()
	} else {
		m.host.Stop()
	}
	m.events.Close()
}

// List is every worker, in the order they were hired.
func (m *Manager) List() []protocol.WorkerInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []protocol.WorkerInfo{}
	for _, w := range m.list() {
		out = append(out, copyInfo(w.info))
	}
	return out
}

// Owner is a worker as the Services board finds the web servers it starts (internal/services).
type Owner struct {
	WorkerID string
	// Pid is its terminal's process, while it runs.
	Pid int
	// Agent says it's an agent itself, not a shell: its own ports (IDE, OAuth callbacks) aren't services.
	Agent bool
	// Cwd is where it works: the project, or its own worktree; Root is the floor's checkout.
	Cwd, Root string
}

// Owners is every worker, for the Services board.
func (m *Manager) Owners() []Owner {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Owner
	for _, w := range m.list() {
		o := Owner{WorkerID: w.info.Id, Agent: w.info.Kind == "agent", Cwd: m.cwd(&w.info), Root: m.o.Dir}
		if w.proc != nil {
			o.Pid = w.proc.Pid()
		}
		out = append(out, o)
	}
	return out
}

// Get is a worker, if it's on this floor.
func (m *Manager) Get(id string) (protocol.WorkerInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return protocol.WorkerInfo{}, false
	}
	return copyInfo(w.info), true
}

func (m *Manager) list() []*worker {
	out := make([]*worker, 0, len(m.order))
	for _, id := range m.order {
		if w := m.workers[id]; w != nil {
			out = append(out, w)
		}
	}
	return out
}

func (m *Manager) deskOccupied(deskID string) bool {
	for _, w := range m.workers {
		if w.info.DeskId == deskID {
			return true
		}
	}
	return false
}

// DeskOccupied says whether someone works at that desk.
func (m *Manager) DeskOccupied(deskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deskOccupied(deskID)
}

// Hire is who to hire at which desk.
type Hire struct {
	DeskID, By, Prompt string
	// "shell", or an agent.
	Kind string
	// The agent's provider: "" for the office's.
	Provider string
	// Model is the one picked for it, if one was (nil): it's checked against its provider's.
	Model  *string
	Effort protocol.AgentEffort
	// Worktree: it works in a git worktree of its own, on a branch made for it.
	Worktree bool
	// Owner is the account that hires it, whose sign-ins it runs on: "" for the office's own.
	Owner string
	// Meeting is the meeting that seats it at the meeting table, and MeetingTree the meeting's
	// worktree it works in, if it has one.
	Meeting     string
	MeetingTree *protocol.MeetingWorktree
}

// Spawn hires a worker at a desk. It returns the worker, or what's wrong.
func (m *Manager) Spawn(h Hire) (protocol.WorkerInfo, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deskID, by, prompt, kind, provider := h.DeskID, h.By, h.Prompt, h.Kind, h.Provider
	if kind != "shell" {
		kind = "agent"
	}
	model, effort := h.Model, h.Effort
	if kind == "agent" && provider == "" {
		d := m.OfficeDefault()
		provider, model, effort = string(d.Provider), d.Model, ""
		if d.Effort != nil {
			effort = *d.Effort
		}
	}
	selected := provider
	if kind != "agent" {
		selected = ""
	}
	if err := providers.ValidateModel(kind, selected, model); err != "" {
		return protocol.WorkerInfo{}, err
	}
	if err := providers.ValidateEffort(kind, selected, string(effort)); err != "" {
		return protocol.WorkerInfo{}, err
	}
	seat, ok := seats[deskID]
	switch {
	case !ok:
		return protocol.WorkerInfo{}, "Unknown desk"
	case !seat.built(m.o.Wing()):
		return protocol.WorkerInfo{}, seat.Label + " isn't built yet: expand the back office first"
	case m.deskOccupied(deskID):
		if seat.Station != "" {
			return protocol.WorkerInfo{}, "The " + stationAgents[seat.Station].Name + " is already there"
		}
		if seat.Beanbag {
			return protocol.WorkerInfo{}, "That bean bag is taken"
		}
		return protocol.WorkerInfo{}, "That desk is taken"
	case kind == "shell" && seat.Station != "":
		return protocol.WorkerInfo{}, "A board agent is always an agent, not a shell"
	case seat.Station != "" && strings.TrimSpace(prompt) == "":
		return protocol.WorkerInfo{}, "Tell the board agent what to do"
	case seat.Room && h.Meeting == "":
		return protocol.WorkerInfo{}, "Only a meeting seats workers at the meeting table: call one in the meeting room"
	case !seat.Room && h.Meeting != "":
		return protocol.WorkerInfo{}, "A meeting seats its workers at the meeting table"
	case h.Meeting != "" && (kind != "agent" || h.Worktree):
		return protocol.WorkerInfo{}, "A meeting seats agents, in its own worktree"
	case kind == "shell" && provider != "":
		return protocol.WorkerInfo{}, "Shell workers do not have an agent provider"
	case kind == "agent" && provider == "custom" && m.o.DefaultProvider != "custom":
		return protocol.WorkerInfo{}, "Custom is not the configured agent provider"
	}
	if kind == "agent" && len(m.Installed([]protocol.AgentProvider{protocol.AgentProvider(provider)})) == 0 && provider != "custom" {
		// Caught here rather than as a terminal that dies at once.
		return protocol.WorkerInfo{}, shared.ProviderNames[provider] + " isn't installed on this machine: install it, or hire with another CLI"
	}
	if kind == "agent" && h.Owner == "" && m.o.SignedOut != nil {
		if why := m.o.SignedOut(provider); why != "" {
			return protocol.WorkerInfo{}, why
		}
	}
	if a := providers.Get(selected); h.Owner != "" && a != nil && a.SignIn != "" && m.o.RunAs != nil && !m.o.RunAs.ClaudeReady(h.Owner) {
		return protocol.WorkerInfo{}, m.o.RunAs.Why(a.SignIn)
	}
	if kind == "agent" && m.o.Ledger != nil {
		if paused := m.o.Ledger.HiringPaused(); paused != "" {
			return protocol.WorkerInfo{}, paused
		}
	}
	if m.o.Full != nil {
		if full := m.o.Full(); full != "" {
			return protocol.WorkerInfo{}, full
		}
	}
	used := map[string]bool{}
	for _, w := range m.workers {
		used[strings.TrimSuffix(w.info.Name, " 🐚")] = true
	}
	name := fmt.Sprintf("Worker %d", len(m.workers)+1)
	for _, n := range shared.WorkerNames {
		if !used[n] {
			name = n
			break
		}
	}
	agent, isAgent := stationAgents[seat.Station]
	if isAgent {
		name = agent.Name
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	var wt *protocol.WorkerInfoWorktree
	if t := h.MeetingTree; t != nil {
		wt = &protocol.WorkerInfoWorktree{Path: t.Path, Branch: t.Branch, Base: t.Base, From: t.From}
	}
	if h.Worktree {
		var err string
		if wt, err = m.newWorktree(name, id); err != "" {
			return protocol.WorkerInfo{}, err
		}
	}
	info := protocol.WorkerInfo{
		Id:        id,
		Kind:      protocol.WorkerKind(kind),
		DeskId:    deskID,
		Name:      name,
		Color:     shared.WorkerColors[mrand.IntN(len(shared.WorkerColors))],
		Status:    "starting",
		Acked:     true,
		CreatedBy: by,
		CreatedAt: float64(time.Now().UnixMilli()),
		Worktree:  wt,
		Cols:      100,
		Rows:      30,
		Viewers:   []string{},
		ViewerIds: []string{},
	}
	if isAgent {
		info.Color = agent.Color
	}
	if kind == "shell" {
		info.Name = name + " 🐚"
		info.Color = "#8d99ae"
	} else {
		p := protocol.AgentProvider(provider)
		info.Provider = &p
		if model != nil && providers.TakesModel(provider) {
			m := *model
			info.Model = &m
		}
		if effort != "" && providers.TakesEffort(provider) {
			e := effort
			info.Effort = &e
		}
		if t := strings.TrimSpace(prompt); t != "" {
			info.Prompt = &t
		}
	}
	if prompt != "" {
		a := truncate(prompt, 80)
		info.Activity = &a
	}
	if h.Meeting != "" {
		mt := h.Meeting
		info.Meeting = &mt
	}
	w := m.newWorker(info, "")
	if h.Owner != "" {
		w.extra = map[string]json.RawMessage{"owner": jsonString(h.Owner)}
	}
	m.workers[id] = w
	m.order = append(m.order, id)
	hire := events.Event{Kind: events.Hire, By: h.By, Name: info.Name, Status: string(info.Kind)}
	hire.SetText(deref(info.Prompt))
	m.record(w, hire)
	if info.Prompt != nil {
		m.notePrompt(w, *info.Prompt)
	}
	// A board agent is told what it's there for ahead of its first request (which is what shows).
	m.launch(w, m.briefed(seat, deref(info.Prompt)), "")
	m.persist()
	return copyInfo(w.info), ""
}

// briefed is a board agent's first request with its brief ahead of it (the station.* prompts).
func (m *Manager) briefed(seat Seat, prompt string) string {
	if seat.Station == "" || prompt == "" {
		return prompt
	}
	return m.o.Prompts.Prompt("station."+seat.Station, nil) + "\n\n" + prompt
}

// Station is a request for the agent standing by a board: typed into its session, which is woken
// up with it if it's asleep, or it's hired there with it when nobody is. It says the agent and
// whether it was just hired, or what's wrong.
func (m *Manager) Station(deskID, by, text, owner string) (protocol.WorkerInfo, bool, string) {
	if seat, ok := seats[deskID]; !ok || seat.Station == "" {
		return protocol.WorkerInfo{}, false, "There is no agent to ask there"
	}
	clean := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	if clean == "" {
		return protocol.WorkerInfo{}, false, "Empty prompt"
	}
	m.mu.Lock()
	var w *worker
	for _, id := range m.order {
		if x := m.workers[id]; x != nil && x.info.DeskId == deskID {
			w = x
			break
		}
	}
	if w == nil {
		m.mu.Unlock()
		info, err := m.Spawn(Hire{DeskID: deskID, By: by, Prompt: clean, Owner: owner})
		return info, true, err
	}
	// Typed into the question it's asking, the prompt would answer it.
	if w.info.Status == "needs_input" {
		m.mu.Unlock()
		return protocol.WorkerInfo{}, false, "The " + w.info.Name + " is waiting on an answer in its terminal"
	}
	id, running := w.info.Id, isRunning(w)
	if !running {
		w.info.LastInput = &protocol.WorkerInfoLastInput{By: by, At: float64(time.Now().UnixMilli())}
	}
	m.mu.Unlock()
	var err string
	if running {
		err = m.Prompt(id, clean, by)
	} else {
		err = m.Resume(id, clean)
	}
	if err != "" {
		return protocol.WorkerInfo{}, false, err
	}
	info, _ := m.Get(id)
	return info, false, ""
}

func (m *Manager) newWorker(info protocol.WorkerInfo, hookToken string) *worker {
	if hookToken == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		hookToken = hex.EncodeToString(b)
	}
	return &worker{info: info, dirty: true, hookToken: hookToken}
}

// Resume starts a worker that isn't running again, carrying on its session, with prompt as its
// next message. It says what's wrong, if anything.
func (m *Manager) Resume(id, prompt string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return "No such worker"
	}
	if isRunning(w) {
		return "Worker is already running"
	}
	if m.checkLost(w, true) {
		return lostMessage(&w.info)
	}
	m.resume(w, prompt)
	return ""
}

func (m *Manager) resume(w *worker, prompt string) {
	clockWork(&w.info, "starting")
	w.info.Status = "starting"
	w.info.ExitCode = nil
	if prompt != "" {
		a := truncate(prompt, 80)
		w.info.Activity = &a
		m.notePrompt(w, prompt)
	}
	// Cut off mid-turn by a restart: it gets on with it, as whoever was watching would have told it to.
	session := deref(w.info.SessionId)
	if prompt == "" && w.interrupted && w.info.Kind == "agent" && session != "" {
		prompt = CarryOnPrompt
	}
	w.interrupted = false
	ev := events.Event{Kind: events.Resume, Session: session}
	ev.SetText(prompt)
	m.record(w, ev)
	// A board agent with no session to carry on starts over, so it needs telling what it's for again.
	if session == "" {
		prompt = m.briefed(seats[w.info.DeskId], prompt)
	}
	m.launch(w, prompt, session)
}

// Kill sends a worker home, and says who it was (false when there's no such worker). What becomes
// of its worktree is SendHome's.
func (m *Manager) Kill(id string) (protocol.WorkerInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return protocol.WorkerInfo{}, false
	}
	m.record(w, events.Event{Kind: events.Home})
	delete(m.workers, id)
	m.namer.forget(id)
	m.removeDrops(id)
	w.stopScan()
	proc := w.proc
	w.proc = nil // so its exit stays quiet
	if proc != nil {
		proc.Kill()
		m.exited(w)
	}
	if session := w.acp; session != nil {
		w.acp = nil
		session.Close()
	}
	if w.screen != nil {
		w.screen.Close()
	}
	info := copyInfo(w.info)
	m.emit(func(e Events) { e.Remove(id, info) })
	m.persist()
	return info, true
}

// Attach opens a worker's terminal for someone: the screen so far, to replay.
func (m *Manager) Attach(id, clientID, name string) (data string, cols, rows int, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return "", 0, 0, false
	}
	found := false
	for i, v := range w.viewers {
		if v.id == clientID {
			w.viewers[i].name = name
			found = true
		}
	}
	if !found {
		w.viewers = append(w.viewers, viewer{clientID, name})
	}
	changed := m.syncViewers(w)
	if !w.info.Acked && w.info.Status != "needs_input" {
		w.info.Acked = true
		changed = true
	}
	if changed {
		m.update(w)
	}
	if w.screen != nil {
		data = w.screen.Snapshot()
	} else {
		data = offlineBanner(w.info)
	}
	return data, int(w.info.Cols), int(w.info.Rows), true
}

// Detach closes a worker's terminal for someone.
func (m *Manager) Detach(id, clientID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.workers[id]; w != nil && m.dropViewer(w, clientID) {
		m.update(w)
	}
}

// DetachAll closes every terminal someone has open.
func (m *Manager) DetachAll(clientID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.list() {
		if m.dropViewer(w, clientID) {
			m.update(w)
		}
	}
}

func (m *Manager) dropViewer(w *worker, clientID string) bool {
	for i, v := range w.viewers {
		if v.id == clientID {
			w.viewers = append(w.viewers[:i:i], w.viewers[i+1:]...)
			return m.syncViewers(w)
		}
	}
	return false
}

func (m *Manager) syncViewers(w *worker) bool {
	names, ids := []string{}, []string{}
	seen := map[string]bool{}
	for _, v := range w.viewers {
		ids = append(ids, v.id)
		if !seen[v.name] {
			seen[v.name] = true
			names = append(names, v.name)
		}
	}
	if slicesEqual(names, w.info.Viewers) && slicesEqual(ids, w.info.ViewerIds) {
		return false
	}
	w.info.Viewers, w.info.ViewerIds = names, ids
	return true
}

// Write is keystrokes from by's browser.
func (m *Manager) Write(id, data, by string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil || !isRunning(w) {
		return
	}
	if w.acp != nil {
		// ACP has no terminal: the session buffers these into a line and sends it on Enter.
		w.acp.WriteInput(data)
	} else {
		w.proc.Write(data)
	}
	changed := m.typed(w, by)
	if w.info.Status == "needs_input" && !w.info.Acked {
		w.info.Acked = true
		changed = true
	}
	if changed {
		m.update(w)
	}
}

// typed remembers who typed last, and says whether that's news: another person, or the same one
// after a pause.
func (m *Manager) typed(w *worker, by string) bool {
	now := time.Now().UnixMilli()
	if l := w.info.LastInput; l != nil && l.By == by && now-int64(l.At) < typedRefresh.Milliseconds() {
		return false
	}
	w.info.LastInput = &protocol.WorkerInfoLastInput{By: by, At: float64(now)}
	return true
}

// Prompt types a prompt into the agent's input box and submits it; by is who sent it, if anyone.
func (m *Manager) Prompt(id, text, by string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return "No such worker"
	}
	return m.prompt(w, text, by)
}

// prompt is Prompt for a worker in hand; m.mu is held.
func (m *Manager) prompt(w *worker, text, by string) string {
	if !isRunning(w) {
		return "Worker is not running"
	}
	clean := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text))
	if clean == "" {
		return "Empty prompt"
	}
	if w.acp != nil {
		w.acp.Prompt(clean)
	} else {
		// Bracketed paste keeps a prompt of many lines one message, then Enter submits it.
		proc := w.proc
		proc.Write("\x1b[200~" + clean + "\x1b[201~")
		time.AfterFunc(120*time.Millisecond, func() { proc.Write("\r") })
	}
	a := truncate(clean, 80)
	w.info.Activity = &a
	m.notePrompt(w, clean)
	ask := events.Event{Kind: events.Ask, By: by}
	ask.SetText(clean)
	m.record(w, ask)
	if by != "" {
		w.info.LastInput = &protocol.WorkerInfoLastInput{By: by, At: float64(time.Now().UnixMilli())}
	}
	m.update(w)
	return ""
}

// Resize fits a worker's terminal to the window it's shown in.
func (m *Manager) Resize(id string, cols, rows int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	// One over ACP has no terminal to resize, but its screen still fits the window it's shown in.
	if w == nil || !isRunning(w) || w.screen == nil {
		return
	}
	cols, rows = min(max(cols, 20), 400), min(max(rows, 5), 200)
	if cols == int(w.info.Cols) && rows == int(w.info.Rows) {
		return
	}
	w.info.Cols, w.info.Rows = float64(cols), float64(rows)
	if w.proc != nil {
		w.proc.Resize(cols, rows)
	}
	w.screen.Resize(cols, rows)
	w.dirty = true
	w.lastLines = nil
	m.update(w)
}

// FullScreens are every running worker's whole screen, for someone walking in.
func (m *Manager) FullScreens() map[string]*pty.Frame {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]*pty.Frame{}
	for _, w := range m.list() {
		if w.screen == nil {
			continue
		}
		var last []string
		if f := w.screen.Frame(&last); f != nil {
			f.Full = true
			out[w.info.Id] = f
		}
	}
	return out
}

// ---------------------------------------------------------------------------

// adapter is an agent's provider's adapter; nil for a shell.
func adapter(info *protocol.WorkerInfo) *providers.Adapter {
	if info.Kind != "agent" {
		return nil
	}
	return providers.Get(deref((*string)(info.Provider)))
}

// exited: a run of a worker is over, so what its provider put in its folder for it can go.
func (m *Manager) exited(w *worker) {
	if a := adapter(&w.info); a != nil && a.Exited != nil {
		a.Exited(m.cwd(&w.info), w.info.Id)
	}
}

// launch starts a worker's terminal; m.mu is held.
func (m *Manager) launch(w *worker, prompt, resumeSession string) {
	info := &w.info
	// Its folder was deleted meanwhile: it waits, marked lost, for someone to rebuild it or send it home.
	if m.checkLost(w, false) {
		clockWork(info, "exited")
		info.Status = "exited"
		m.update(w)
		return
	}
	// The new terminal starts with what the last one showed (on a resume).
	prelude := ""
	if w.screen != nil {
		prelude = w.screen.Snapshot() + "\r\n"
		w.screen.Close()
	}
	w.screen = pty.NewScreen(int(info.Cols), int(info.Rows))
	if prelude != "" {
		w.screen.Write([]byte(prelude))
	}
	w.fresh = w.screen.Mark()
	w.lastLines, w.dirty, w.busy = nil, true, false

	shell := defaultShell()
	isShell := info.Kind == "shell"
	a := adapter(info)
	provider := deref((*string)(info.Provider))
	command := m.command(info)
	cwd := m.cwd(info)
	var file string
	var args []string
	plan := providers.Plan{}
	if isShell {
		file, args = shell, []string{"-l"}
	} else {
		var base []string
		if provider == m.o.DefaultProvider {
			file = m.agentPath
			base = append(base, m.o.AgentArgs...)
		} else {
			file = resolve(command)
		}
		executable := file
		if executable == "" {
			executable = command
		}
		if a != nil {
			m.freshRun(w)
			var err error
			c := m.customize(info, cwd)
			first := prompt
			// A CLI that takes no rules on its command line reads them ahead of its first message.
			if pre := c.Preamble(); pre != "" && !a.TakesCustom && first != "" && resumeSession == "" {
				first = pre + "\n---\n\n" + first
			}
			plan, err = a.Launch(providers.Launch{Info: info, Executable: executable, Args: base, Prompt: first, Resume: resumeSession, Station: seats[info.DeskId].Station, Cwd: cwd, Setup: m.setups[a.ID], Custom: c})
			if err != nil {
				m.startFailed(w, err.Error())
				return
			}
		} else {
			plan.Args = base
		}
		args = plan.Args
		if plan.RotateToken {
			w.hookToken = newToken()
		}
		w.pendingPrompt = plan.PendingPrompt
		if file == "" {
			// Not found on PATH: let a login shell find it (nvm, asdf, ~/.local/bin ...).
			line := "exec " + command
			for _, a := range args {
				line += " " + shq(a)
			}
			file, args = shell, []string{"-l", "-i", "-c", line}
		}
	}
	env := map[string]string{}
	for _, kv := range childEnv() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	env["TERM"], env["COLORTERM"] = "xterm-256color", "truecolor"
	env["AGENT_OFFICE_WORKER_ID"], env["AGENT_OFFICE_HOOK_URL"], env["AGENT_OFFICE_HOOK_TOKEN"] = info.Id, m.o.HookURL, w.hookToken
	for k, v := range plan.Env {
		env[k] = v
	}
	// Where Codex logs its sessions, for reading its token counts (usage.go).
	if s, ok := m.hookState(w).(*codexState); ok && info.Kind == "agent" {
		s.home = usage.CodexHome(cwd, func(k string) string { return env[k] })
	}
	// Whichever agent it runs, a worker reaches the office's workers with office-workers.
	// An agent whose CLI can't have its commands rewritten (all but Claude Code) runs builds and
	// tests through squeeze by the shims first on its PATH (squeeze.Shims).
	if m.officeBin != "" {
		shims := ""
		if m.shims != "" && info.Kind == "agent" && deref(info.Provider) != "claude" {
			shims = m.shims
		}
		env["PATH"] = strings.Join(slices.DeleteFunc([]string{shims, m.officeBin, env["PATH"]}, func(s string) bool { return s == "" }), string(os.PathListSeparator))
		env["AGENT_OFFICE_SQUEEZE_STORE"] = filepath.Join(m.o.DataDir, "squeeze")
		env["AGENT_OFFICE_SAVINGS"] = filepath.Join(m.o.DataDir, savings.File)
	}
	// A floor with the code tools off: the office-code MCP server lists none, and its command says so.
	if !m.codeTools() {
		env["AGENT_OFFICE_CODE_TOOLS"] = "off"
	}
	// Computer use, when the machine has it on: the office-hands MCP server lists its tools.
	if m.o.Hands != nil && w.owner() == "" && m.o.Hands() {
		env["AGENT_OFFICE_HANDS"] = "on"
	}
	// The web tools, when the machine has them on; a browser's cookies only for the owner's workers.
	if m.o.Web != nil && m.o.Web() {
		env["AGENT_OFFICE_WEB"] = "on"
		if m.o.WebCookies != nil && w.owner() == "" {
			if c := m.o.WebCookies(); c != "" {
				env["AGENT_OFFICE_WEB_COOKIES"] = c
			}
		}
	}
	if m.o.Browser != nil && w.owner() == "" && m.o.Browser() {
		env["AGENT_OFFICE_BROWSER"] = "on"
	}
	if owner := w.owner(); owner != "" && m.o.RunAs != nil {
		if a != nil && a.SignIn != "" && !m.o.RunAs.ClaudeReady(owner) {
			m.startFailed(w, "whoever hired "+info.Name+" ("+info.CreatedBy+") isn't signed in to Claude — they can sign in under ☰ → 🔐 Your sign-ins, then press R here")
			return
		}
		m.o.RunAs.Apply(owner, env, []string{m.o.Dir, cwd}, "")
	}
	if a != nil && a.Transport == "acp" {
		// No terminal, and no command line for prompts or resuming: the office holds an ACP
		// connection instead, and draws what it says on this same screen.
		m.launchACP(w, file, args, cwd, env, prompt, resumeSession)
		m.update(w)
		m.persist()
		return
	}
	if plan.FinishEnv != nil {
		if err := plan.FinishEnv(env); err != nil {
			m.startFailed(w, err.Error())
			return
		}
	}
	proc, err := m.host.Spawn(pty.SpawnOpts{File: file, Args: args, Cwd: cwd, Env: env, Cols: int(info.Cols), Rows: int(info.Rows), Prelude: prelude})
	if err != nil {
		m.startFailed(w, err.Error())
		return
	}
	// One that says itself when it's up starts out 'starting'.
	if a == nil || a.BootHint == "" {
		clockWork(info, "idle")
		info.Status = "idle"
	}
	m.follow(w, proc, resumeSession)
	m.update(w)
	m.persist()
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// adopt takes back a terminal the host kept running while the office was down; m.mu is held.
func (m *Manager) adopt(w *worker, a *pty.Adopted, saved *savedPty) {
	info := &w.info
	w.interrupted = false // it kept working through the restart
	info.Cols, info.Rows = float64(a.Cols), float64(a.Rows)
	if w.screen != nil {
		w.screen.Close()
	}
	w.screen = pty.NewScreen(a.Cols, a.Rows)
	w.screen.Write([]byte(a.Snapshot))
	// Scrollback and all: only what it prints from here on can say it's stuck on a login.
	w.fresh = w.screen.Mark()
	w.lastLines, w.dirty = nil, true
	m.setTitle(w, a.Title)
	if info.Status == "offline" {
		clockWork(info, saved.Status)
		info.Status = saved.Status
		info.Acked = saved.Acked
		info.WaitingSince = saved.WaitingSince
	}
	m.follow(w, a.Proc, "")
	if ad := adapter(info); a.Busy && ad != nil && ad.Progress {
		w.busy = true
		m.onProgress(w, true)
	}
	m.update(w)
}

// follow shows a worker's terminal output as it comes, and deals with the program ending; m.mu
// is held.
func (m *Manager) follow(w *worker, proc pty.Proc, resumeSession string) {
	info := &w.info
	w.proc = proc
	screen := w.screen
	onData := func(data string) {
		screen.Write([]byte(data))
		if w.proc != proc {
			return
		}
		w.dirty = true
		if len(w.viewers) > 0 {
			ids := viewerIDs(w)
			id := info.Id
			m.emit(func(e Events) { e.Data(id, data, ids) })
		}
	}
	onExit := func(x pty.Exit) {
		// Not for a run it has since replaced; one sent home has had its say already.
		if w.proc == proc {
			m.exited(w)
		}
		if w.proc != proc || m.workers[info.Id] != w {
			return
		}
		w.proc = nil
		if x.Error != "" {
			m.startFailed(w, x.Error)
			return
		}
		// The terminal host died and took the program with it: nothing the worker did.
		if x.Lost && !m.closing {
			if midTurn(w) {
				w.interrupted = true
			}
			m.resume(w, "")
			return
		}
		if a := adapter(info); a != nil && a.ScanOnExit && !m.closing {
			m.scheduleScan(w)
		}
		// Resuming a conversation Claude no longer has exits before Claude ever starts: start a
		// fresh one rather than leave the worker asleep.
		if a := adapter(info); a != nil && a.FreshIfResumeFails && resumeSession != "" && info.Status == "starting" && !m.closing {
			n := info.Name
			m.emit(func(e Events) { e.Toast(n+"'s last conversation couldn't be resumed — starting a fresh one", "warn") })
			m.launch(w, "", "")
			return
		}
		code := float64(x.Code)
		info.ExitCode = &code
		m.record(w, events.Event{Kind: events.Exit, Session: deref(info.SessionId), Text: fmt.Sprint(x.Code)})
		clockWork(info, "exited")
		info.Status = "exited"
		hint := ""
		if info.Kind == "shell" {
			hint = " — press R to restart"
		} else if deref(info.SessionId) != "" {
			hint = " — press R to resume"
		}
		msg := fmt.Sprintf("\r\n\x1b[2m[%s exited with code %d%s]\x1b[0m\r\n", info.Name, x.Code, hint)
		m.write(w, msg)
		m.update(w)
		m.persist()
		m.syncBranch(w)
	}
	// Replay early events under the lock already held by follow. Live callbacks take that
	// same lock, so their events cannot overtake the replay.
	buffered, exited := proc.Subscribe(func(data string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		onData(data)
	}, func(exit pty.Exit) {
		m.mu.Lock()
		defer m.mu.Unlock()
		onExit(exit)
	})
	for _, data := range buffered {
		onData(data)
	}
	if exited != nil {
		onExit(*exited)
	}
	// Still quiet a while after starting: blocked on a person (folder trust, login, first run).
	time.AfterFunc(bootWait, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if info.Status != "starting" || w.proc != proc {
			return
		}
		if a := adapter(info); a != nil && a.BootHint != "" {
			hint := a.BootHint
			w.bootBlocked = true
			info.Activity = &hint
			m.setStatus(w, "needs_input")
		} else {
			m.setStatus(w, "idle")
		}
	})
}

// checkBlocked: an agent can sit at its prompt without being usable, stuck on a first-run screen
// or not signed in on this machine (providers.Adapter.Blocked). That needs a human, until the
// screen moves on; m.mu is held.
func (m *Manager) checkBlocked(w *worker) {
	a := adapter(&w.info)
	if a == nil || a.Blocked == nil || w.screen == nil {
		return
	}
	s := w.info.Status
	if s != "starting" && s != "idle" && !(w.bootBlocked && s == "needs_input") {
		return
	}
	// Only this run's output counts: a "Not logged in" in the scrollback from before is old news.
	blocked := a.Blocked(w.screen.TextFrom(w.fresh), s == "starting" || w.bootBlocked)
	if blocked != "" && s != "needs_input" {
		w.bootBlocked = true
		w.info.Activity = &blocked
		m.setStatus(w, "needs_input")
	} else if blocked == "" && w.bootBlocked && s == "needs_input" {
		w.bootBlocked = false
		w.info.Activity = nil
		m.setStatus(w, "idle")
	}
}

// write puts a line of the office's own on a worker's screen and in its open terminals.
func (m *Manager) write(w *worker, msg string) {
	if w.screen != nil {
		w.screen.Write([]byte(msg))
	}
	if len(w.viewers) > 0 {
		ids := viewerIDs(w)
		id := w.info.Id
		m.emit(func(e Events) { e.Data(id, msg, ids) })
	}
	w.dirty = true
}

func (m *Manager) startFailed(w *worker, message string) {
	what := m.command(&w.info)
	clockWork(&w.info, "exited")
	w.info.Status = "exited"
	code := -1.0
	w.info.ExitCode = &code
	failed := events.Event{Kind: events.Error, Status: "exited"}
	failed.SetText("Failed to start " + what + ": " + message)
	m.record(w, failed)
	m.write(w, fmt.Sprintf("\r\n\x1b[31mFailed to start %s: %s\x1b[0m\r\n", what, message))
	m.emit(func(e Events) { e.Toast(fmt.Sprintf("Could not start %s: %s", what, message), "error") })
	m.update(w)
}

// command is what a worker's terminal runs: the shell, --agent, or another provider's CLI.
func (m *Manager) command(info *protocol.WorkerInfo) string {
	if info.Kind == "shell" {
		return defaultShell()
	}
	p := deref((*string)(info.Provider))
	if p == "" || p == m.o.DefaultProvider {
		return m.o.AgentCmd
	}
	if bin := shared.ProviderBins[p]; bin != "" {
		return bin
	}
	return m.o.AgentCmd
}

func (m *Manager) setTitle(w *worker, title string) {
	clean := strings.TrimSpace(leadingNoise.ReplaceAllString(title, ""))
	if clean == "" || clean == deref(w.info.Title) || providers.TitleNoise(clean) {
		return
	}
	w.info.Title = &clean
	m.update(w)
}

var leadingNoise = regexp.MustCompile(`^[^\p{L}\p{N}]+`)

// onProgress follows Claude's OSC 9;4 reports: busy is working, not busy is done.
func (m *Manager) onProgress(w *worker, busy bool) {
	s := w.info.Status
	if busy && (s == "idle" || s == "done" || s == "starting") {
		m.setStatus(w, "working")
	} else if !busy && (s == "working" || (s == "needs_input" && !w.bootBlocked)) {
		m.setStatus(w, "done")
	}
}

func (m *Manager) setStatus(w *worker, status protocol.WorkerStatus) {
	if w.info.Status == status {
		return
	}
	if w.info.Status == "needs_input" {
		w.leftNeedsInputAt = float64(time.Now().UnixMilli())
	}
	clockWork(&w.info, status)
	w.info.Status = status
	if status != "working" && status != "needs_input" {
		w.info.Action = nil
	}
	if status == "done" || status == "needs_input" {
		w.info.Acked = status == "done" && (len(w.viewers) > 0 || w.info.Meeting != nil)
		now := float64(time.Now().UnixMilli())
		w.info.WaitingSince = &now
	} else {
		w.info.Acked = true
	}
	m.update(w)
	if (w.proc != nil && w.proc.ID() != "") || w.acp != nil {
		m.persist()
	}
	// At rest: it may have made a branch of its own this turn, and opened its PR from there.
	if status == "done" || status == "idle" {
		m.syncBranch(w)
	}
}

// notePrompt: a new message for a worker, shown on its card at once and its task (re)named.
func (m *Manager) notePrompt(w *worker, prompt string) {
	if w.info.Kind != "agent" {
		return
	}
	clean := strings.TrimSpace(spaces.ReplaceAllString(prompt, " "))
	// Bare slash commands, repeats and the office's own carry-on aren't new work.
	if clean == "" || slashOnly.MatchString(clean) || (len(w.prompts) > 0 && w.prompts[len(w.prompts)-1] == clean) || clean == CarryOnPrompt {
		return
	}
	w.prompts = append(w.prompts, clean)
	if len(w.prompts) > taskPrompts {
		w.prompts = w.prompts[len(w.prompts)-taskPrompts:]
	}
	had := w.info.Task != nil
	if !had {
		t := fallbackTask(clean)
		w.info.Task = &t
	}
	if a := adapter(&w.info); a == nil || !a.NamesTasks {
		return // the office names tasks for Claude's workers, and a custom --agent's
	}
	// "yes", "go ahead", "2": a reply within the same task.
	if had && units(clean) < 16 {
		return
	}
	m.name(w)
}

const (
	// taskTools is how many of its latest tool calls the namer sees.
	taskTools = 10
	// While a worker works, its task is named again after this many tool calls, at most this often.
	taskRefreshTools = 8
	taskRefresh      = 90 * time.Second
)

// noteTool: a tool call it made, for naming its task.
func (m *Manager) noteTool(w *worker, tool string) {
	if a := adapter(&w.info); a == nil || !a.NamesTasks {
		return
	}
	w.tools = append(w.tools, tool)
	if len(w.tools) > taskTools {
		w.tools = slices.Clone(w.tools[len(w.tools)-taskTools:])
	}
	w.toolsSinceNamed++
	if w.info.Task != nil && w.toolsSinceNamed >= taskRefreshTools && time.Since(w.namedAt) > taskRefresh {
		m.name(w)
	}
}

// clearTask: a new conversation (/clear, another session), so a new task.
func (m *Manager) clearTask(w *worker) {
	w.taskEpoch++
	w.prompts, w.tools, w.toolsSinceNamed = nil, nil, 0
	m.namer.forget(w.info.Id)
	if w.info.Task == nil {
		return
	}
	w.info.Task = nil
	m.update(w)
	m.persist()
}

// name has its task named from its latest prompts and tool calls.
func (m *Manager) name(w *worker) {
	if a := adapter(&w.info); a == nil || !a.NamesTasks {
		return
	}
	w.toolsSinceNamed = 0
	w.namedAt = time.Now()
	var previous *protocol.WorkerTask
	if w.info.Task != nil && len(w.prompts) > 1 {
		t := *w.info.Task
		previous = &t
	}
	m.namer.request(w.info.Id, taskContext{prompts: slices.Clone(w.prompts), tools: slices.Clone(w.tools), previous: previous, epoch: w.taskEpoch})
}

var slashOnly = regexp.MustCompile(`^/\S+$`)

// named: the namer's answer.
func (m *Manager) named(id string, task protocol.WorkerTask, ctx taskContext) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil || w.taskEpoch != ctx.epoch {
		return
	}
	w.info.Task = &task
	m.update(w)
	m.persist()
}

func (m *Manager) update(w *worker) {
	info := copyInfo(w.info)
	m.emit(func(e Events) { e.Update(info) })
}

// emit hands an event to the office in order, outside the manager's lock.
func (m *Manager) emit(f func(Events)) {
	ev := m.o.Events
	if ev == nil {
		return
	}
	m.events.Push(func() { f(ev) })
}

// flushLoop sends every screen that changed, and follows progress reports and titles.
func (m *Manager) flushLoop() {
	t := time.NewTicker(screenInterval)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
		}
		m.mu.Lock()
		now := time.Now()
		for _, w := range m.list() {
			if w.screen == nil {
				continue
			}
			if a := adapter(&w.info); w.proc != nil && a != nil && a.Progress {
				if busy := w.screen.Busy(); busy != w.busy {
					w.busy = busy
					m.onProgress(w, busy)
				}
			}
			if t := w.screen.Title(); t != "" {
				m.setTitle(w, t)
			}
			// Diffs can be dropped for slow clients, so the whole screen goes now and then.
			if now.Sub(w.keyframeAt) > keyframeEvery {
				w.keyframeAt = now
				w.lastLines = nil
				w.dirty = true
			}
			if !w.dirty {
				continue
			}
			w.dirty = false
			m.checkBlocked(w)
			if f := w.screen.Frame(&w.lastLines); f != nil {
				id := w.info.Id
				m.emit(func(e Events) { e.Screen(id, f) })
			}
		}
		m.mu.Unlock()
	}
}

// ---------------------------------------------------------------------------

func offlineBanner(info protocol.WorkerInfo) string {
	hint := ""
	if info.Kind == "shell" {
		hint = " Press R to restart it."
	} else if deref(info.SessionId) != "" {
		hint = " Press R to resume the session."
	}
	return "\x1b[2m" + info.Name + " is not running." + hint + "\x1b[0m\r\n"
}

// midTurn says whether a worker was in the middle of something it should carry on with.
func midTurn(w *worker) bool {
	return w.info.Status == "working" || (w.info.Status == "needs_input" && !w.bootBlocked)
}

// clockWork keeps count of how long a worker has worked as it goes into next (clock.ts).
func clockWork(info *protocol.WorkerInfo, next protocol.WorkerStatus) {
	now := float64(time.Now().UnixMilli())
	if next == "working" {
		if info.WorkingSince == nil {
			info.WorkingSince = &now
		}
		return
	}
	if info.WorkingSince == nil {
		return
	}
	ms := deref(info.WorkedMs) + max(0, now-*info.WorkingSince)
	if ms > 0 {
		info.WorkedMs = &ms
	}
	info.WorkingSince = nil
}

func viewerIDs(w *worker) []string {
	ids := make([]string, len(w.viewers))
	for i, v := range w.viewers {
		ids[i] = v.id
	}
	return ids
}

func copyInfo(i protocol.WorkerInfo) protocol.WorkerInfo {
	i.Viewers = append([]string{}, i.Viewers...)
	i.ViewerIds = append([]string{}, i.ViewerIds...)
	return i
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func itoa(n int) string { return fmt.Sprint(n) }

func defaultShell() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return "/bin/bash"
}

// resolve is a command's full path on PATH, or "" when it isn't there.
func resolve(cmd string) string {
	if cmd == "" {
		return ""
	}
	p, err := exec.LookPath(cmd)
	if err != nil {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// shq quotes a word for a POSIX shell.
func shq(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~=%") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ChildEnv is the office's environment as everything it runs gets it (childEnv).
func ChildEnv() []string { return childEnv() }

// Resolve is where cmd is on the PATH, or "".
func Resolve(cmd string) string { return resolve(cmd) }

// childEnv is the office's environment, minus anything that would make a worker think it's a
// nested agent session.
func childEnv() []string {
	drop := map[string]bool{}
	for _, k := range shared.ScrubEnv {
		drop[k] = true
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] {
			continue
		}
		scrub := false
		for _, p := range shared.ScrubPrefixes {
			scrub = scrub || strings.HasPrefix(k, p)
		}
		if !scrub {
			out = append(out, kv)
		}
	}
	return out
}

// customize lays out what an agent gets of the person's rules, skills and MCP servers as it starts,
// and puts the skills in its worktree when the office made it one.
func (m *Manager) customize(info *protocol.WorkerInfo, cwd string) *providers.Custom {
	if m.o.Customize == nil {
		return nil
	}
	set := m.o.Customize()
	if info.Worktree != nil {
		if err := custom.SyncWorktree(cwd, set.Skills); err != nil {
			log.Printf("agent-office: couldn't put the skills in %s's worktree: %v", info.Name, err)
		}
	}
	c, err := set.Build(filepath.Join(m.o.DataDir, "custom-built"))
	if err != nil {
		log.Printf("agent-office: couldn't lay out the workers' rules and skills: %v", err)
	}
	return c
}
