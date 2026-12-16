// Package workers runs a floor's workers: agents and shells hired at its desks, each in a terminal
// of its own that the office mirrors for everyone (src/server/workers/manager.ts).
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
	mrand "math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/pty"
	"github.com/kritnambutt/agent-office/internal/shared"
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
	Events          Events
	// How many rows the floor's back office is built out.
	Wing func() int
	// Runs the terminals: nil for a new one on DataDir.
	Host *pty.Client
}

type viewer struct{ id, name string }

type worker struct {
	info        protocol.WorkerInfo
	proc        pty.Proc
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
	events *queue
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
	m.events = newQueue()
	m.agentPath = resolve(o.AgentCmd)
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
	m.namer = newNamer(claude, childEnv(), m.named)
	m.restore()
	go m.flushLoop()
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
		if w.proc == nil {
			m.resume(w, "")
		}
	}
}

// Shutdown stops the workers: keep leaves their terminals running in the host for the next office
// (a restart), else they end with it.
func (m *Manager) Shutdown(keep bool) {
	m.mu.Lock()
	m.closing = true
	m.stopping = !keep
	close(m.stop)
	for _, w := range m.list() {
		if keep && w.proc != nil && w.proc.ID() != "" {
			continue
		}
		if keep && midTurn(w) {
			w.interrupted = true
		}
		if w.proc != nil {
			w.proc.Kill()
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
	m.events.close()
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
	Provider, Model string
	Effort          protocol.AgentEffort
}

// Spawn hires a worker at a desk. It returns the worker, or what's wrong.
func (m *Manager) Spawn(h Hire) (protocol.WorkerInfo, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deskID, by, prompt, kind, provider := h.DeskID, h.By, h.Prompt, h.Kind, h.Provider
	if kind != "shell" {
		kind = "agent"
	}
	if kind == "agent" && provider == "" {
		provider = m.o.DefaultProvider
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
	case seat.Station != "":
		return protocol.WorkerInfo{}, "Board agents come with the boards" // the issues, pulls and queue boards
	case seat.Room:
		return protocol.WorkerInfo{}, "Only a meeting seats workers at the meeting table: call one in the meeting room"
	case kind == "shell" && provider != "":
		return protocol.WorkerInfo{}, "Shell workers do not have an agent provider"
	case kind == "agent" && provider == "custom" && m.o.DefaultProvider != "custom":
		return protocol.WorkerInfo{}, "Custom is not the configured agent provider"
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
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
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
		Cols:      100,
		Rows:      30,
		Viewers:   []string{},
		ViewerIds: []string{},
	}
	if kind == "shell" {
		info.Name = name + " 🐚"
		info.Color = "#8d99ae"
	} else {
		p := protocol.AgentProvider(provider)
		info.Provider = &p
		if h.Model != "" {
			info.Model = &h.Model
		}
		if h.Effort != "" && provider == "claude" {
			info.Effort = &h.Effort
		}
		if t := strings.TrimSpace(prompt); t != "" {
			info.Prompt = &t
		}
	}
	if prompt != "" {
		a := truncate(prompt, 80)
		info.Activity = &a
	}
	w := m.newWorker(info, "")
	m.workers[id] = w
	m.order = append(m.order, id)
	if info.Prompt != nil {
		m.notePrompt(w, *info.Prompt)
	}
	m.launch(w, deref(info.Prompt), "")
	m.persist()
	return copyInfo(w.info), ""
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
	if w.proc != nil {
		return "Worker is already running"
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
	m.launch(w, prompt, session)
}

// Kill sends a worker home.
func (m *Manager) Kill(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return
	}
	delete(m.workers, id)
	m.namer.forget(id)
	proc := w.proc
	w.proc = nil // so its exit stays quiet
	if proc != nil {
		proc.Kill()
	}
	if w.screen != nil {
		w.screen.Close()
	}
	info := copyInfo(w.info)
	m.emit(func(e Events) { e.Remove(id, info) })
	m.persist()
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
	if w == nil || w.proc == nil {
		return
	}
	w.proc.Write(data)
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
	if w.proc == nil {
		return "Worker is not running"
	}
	clean := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text))
	if clean == "" {
		return "Empty prompt"
	}
	// Bracketed paste keeps a prompt of many lines one message, then Enter submits it.
	proc := w.proc
	proc.Write("\x1b[200~" + clean + "\x1b[201~")
	time.AfterFunc(120*time.Millisecond, func() { proc.Write("\r") })
	a := truncate(clean, 80)
	w.info.Activity = &a
	m.notePrompt(w, clean)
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
	if w == nil || w.proc == nil || w.screen == nil {
		return
	}
	cols, rows = min(max(cols, 20), 400), min(max(rows, 5), 200)
	if cols == int(w.info.Cols) && rows == int(w.info.Rows) {
		return
	}
	w.info.Cols, w.info.Rows = float64(cols), float64(rows)
	w.proc.Resize(cols, rows)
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

var titleNoise = map[string]*regexp.Regexp{"claude": regexp.MustCompile(`(?i)^claude( code)?$`)}

// bootHint is what an agent that says itself when it's up is doing while it doesn't: Claude's
// SessionStart hook.
var bootHint = map[string]string{"claude": "Waiting on a setup prompt (trust / login) — open the terminal"}

// launch starts a worker's terminal; m.mu is held.
func (m *Manager) launch(w *worker, prompt, resumeSession string) {
	info := &w.info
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
	w.lastLines, w.dirty, w.busy = nil, true, false

	shell := defaultShell()
	isShell := info.Kind == "shell"
	provider := deref((*string)(info.Provider))
	command := m.command(info)
	var file string
	var args []string
	switch {
	case isShell:
		file, args = shell, []string{"-l"}
	default:
		if provider == m.o.DefaultProvider {
			file = m.agentPath
			args = append(args, m.o.AgentArgs...)
		} else {
			file = resolve(command)
		}
		args = append(args, launchArgs(provider, info, prompt, resumeSession)...)
		if file == "" {
			// Not found on PATH: let a login shell find it (nvm, asdf, ~/.local/bin ...).
			line := "exec " + command
			for _, a := range args {
				line += " " + shq(a)
			}
			file, args = shell, []string{"-l", "-i", "-c", line}
		}
	}
	env := childEnv()
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor", "AGENT_OFFICE_WORKER_ID="+info.Id, "AGENT_OFFICE_HOOK_TOKEN="+w.hookToken)
	envMap := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	proc, err := m.host.Spawn(pty.SpawnOpts{File: file, Args: args, Cwd: m.o.Dir, Env: envMap, Cols: int(info.Cols), Rows: int(info.Rows), Prelude: prelude})
	if err != nil {
		m.startFailed(w, err.Error())
		return
	}
	// One that says itself when it's up starts out 'starting'.
	if isShell || bootHint[provider] == "" {
		clockWork(info, "idle")
		info.Status = "idle"
	}
	m.follow(w, proc, resumeSession)
	m.update(w)
	m.persist()
}

// launchArgs is a provider's command line for a run, after the office's --agent-args.
func launchArgs(provider string, info *protocol.WorkerInfo, prompt, resumeSession string) []string {
	var args []string
	if provider == "claude" {
		if info.Model != nil {
			args = append(args, "--model", *info.Model)
		}
		if info.Effort != nil {
			args = append(args, "--effort", string(*info.Effort))
		}
		if resumeSession != "" {
			args = append(args, "--resume", resumeSession)
		}
		if prompt != "" {
			// `--` so a prompt like "- fix login" is never read as an option.
			args = append(args, "--", prompt)
		}
		return args
	}
	// The other providers' own command lines come with their adapters: until then, the prompt.
	if prompt != "" {
		args = append(args, prompt)
	}
	return args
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
	w.lastLines, w.dirty = nil, true
	m.setTitle(w, a.Title)
	if info.Status == "offline" {
		clockWork(info, saved.Status)
		info.Status = saved.Status
		info.Acked = saved.Acked
		info.WaitingSince = saved.WaitingSince
	}
	m.follow(w, a.Proc, "")
	if a.Busy && w.info.Kind == "agent" && deref((*string)(info.Provider)) == "claude" {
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
	proc.OnData(func(data string) {
		m.mu.Lock()
		defer m.mu.Unlock()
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
	})
	proc.OnExit(func(x pty.Exit) {
		m.mu.Lock()
		defer m.mu.Unlock()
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
		// Resuming a conversation Claude no longer has exits before Claude ever starts: start a
		// fresh one rather than leave the worker asleep.
		if deref((*string)(info.Provider)) == "claude" && resumeSession != "" && info.Status == "starting" && !m.closing {
			n := info.Name
			m.emit(func(e Events) { e.Toast(n+"'s last conversation couldn't be resumed — starting a fresh one", "warn") })
			m.launch(w, "", "")
			return
		}
		code := float64(x.Code)
		info.ExitCode = &code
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
	})
	// Still quiet a while after starting: blocked on a person (folder trust, login, first run).
	time.AfterFunc(bootWait, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if info.Status != "starting" || w.proc != proc {
			return
		}
		if hint := bootHint[deref((*string)(info.Provider))]; hint != "" && info.Kind == "agent" {
			w.bootBlocked = true
			info.Activity = &hint
			m.setStatus(w, "needs_input")
		} else {
			m.setStatus(w, "idle")
		}
	})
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
	if re := titleNoise[deref((*string)(w.info.Provider))]; clean == "" || clean == deref(w.info.Title) || (re != nil && re.MatchString(clean)) {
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
	if w.proc != nil && w.proc.ID() != "" {
		m.persist()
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
	if deref((*string)(w.info.Provider)) != "claude" {
		return // the office names tasks for Claude's workers (ProviderAdapter.namesTasks)
	}
	// "yes", "go ahead", "2": a reply within the same task.
	if had && units(clean) < 16 {
		return
	}
	var previous *protocol.WorkerTask
	if w.info.Task != nil && len(w.prompts) > 1 {
		t := *w.info.Task
		previous = &t
	}
	m.namer.request(w.info.Id, taskContext{prompts: append([]string{}, w.prompts...), previous: previous, epoch: w.taskEpoch})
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
	m.events.push(func() { f(ev) })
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
			if w.proc != nil && w.info.Kind == "agent" && deref((*string)(w.info.Provider)) == "claude" {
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
