// Package deps is the office's setup: everything its features need on this computer that doesn't
// come with the app (whisper-server and its speech model for dictation, yt-dlp, gallery-dl and
// ffmpeg for downloads, Tailscale for the phone, macOS's permissions for computer use), whether
// each is there, and installing what's missing for the person, with its progress, so they never
// have to open a terminal for it.
//
// The list lives here and nowhere else (the way Voicebox keeps its models in its backend): the
// harness shows whatever List says. A feature that needs something new adds a Need to needs.go, and
// the Setup window opens by itself the first time someone sees it missing.
package deps

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// What a need is.
const (
	KindTool       = "tool"       // a command the office runs
	KindModel      = "model"      // a file it downloads
	KindPermission = "permission" // something macOS has to allow
	KindApp        = "app"        // an app the person installs and signs in to themselves
)

// Need is one thing a feature needs.
type Need struct {
	ID      string
	Title   string
	Feature string // the feature it's for, which the Setup window groups by
	Why     string
	Size    string // how big, or how long it takes, for the person to judge
	Kind    string
	// Optional ones aren't in "Install everything" and don't open the Setup window by themselves.
	Optional bool
	// OS is the systems it's for (runtime.GOOS); empty is every one.
	OS []string
	// Pack is the topic preset it comes in (presets.go), when it's only for one: Setup's list leaves
	// those out, and the Presets pane shows them.
	Pack string
	// After are needs installed first, when they're missing.
	After []string
	// Check says whether it's there.
	Check func(*Env) Found
	// Install puts it there; nil when the person has to do it (Open says where).
	Install func(context.Context, *Env, *Job) error
	// Remove takes it away again, for what the marketplace puts in a plugin (skills, MCP servers).
	Remove func(*Env) error
	// Open takes the person to where they do it themselves: a settings pane, a download page.
	Open      func(*Env) error
	OpenLabel string
}

// Found is whether a need is met.
type Found struct {
	OK    bool   `json:"ok"`
	Where string `json:"where,omitempty"` // the file, or what it found
	Note  string `json:"note,omitempty"`  // what's wrong, or how it will be installed
	// Blocked is why Install can't run now (another need it can't install itself is missing).
	Blocked string `json:"blocked,omitempty"`
	// OpenLabel is Open's button for now, when it isn't the need's own (Allow becomes Ask again).
	OpenLabel string `json:"-"`
}

// Item is a need as the Setup window shows it.
type Item struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Feature    string   `json:"feature"`
	Why        string   `json:"why"`
	Size       string   `json:"size,omitempty"`
	Kind       string   `json:"kind"`
	Optional   bool     `json:"optional,omitempty"`
	Found      Found    `json:"found"`
	CanInstall bool     `json:"canInstall"`
	CanRemove  bool     `json:"canRemove,omitempty"`
	OpenLabel  string   `json:"openLabel,omitempty"`
	Job        *JobView `json:"job,omitempty"`
}

// Job states.
const (
	Queued   = "queued"
	Running  = "running"
	Done     = "done"
	Failed   = "failed"
	Canceled = "canceled"
)

// keepLines is how much of an install's output the window shows.
const keepLines = 14

// Job is one install: where it's got to, and the last of what it printed.
type Job struct {
	mu       sync.Mutex
	state    string
	progress float64 // 0..1, or -1 while there's no telling
	step     string
	lines    []string
	err      string
	ended    time.Time
	cancel   context.CancelFunc
	echo     func(string)
}

// JobView is a Job as the window shows it.
type JobView struct {
	State    string   `json:"state"`
	Progress float64  `json:"progress"`
	Step     string   `json:"step,omitempty"`
	Log      []string `json:"log,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// Step says what it's doing now, with no telling how far through until Progress says.
func (j *Job) Step(s string) {
	j.mu.Lock()
	j.step, j.progress = s, -1
	j.mu.Unlock()
	j.Log("› " + s)
}

// Progress is how far through the step it is, 0..1.
func (j *Job) Progress(p float64) {
	j.mu.Lock()
	j.progress = max(0, min(1, p))
	j.mu.Unlock()
}

// Log keeps a line of what it printed.
func (j *Job) Log(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	j.mu.Lock()
	if n := len(j.lines); n > 0 && j.lines[n-1] == line {
		j.mu.Unlock()
		return
	}
	j.lines = append(j.lines, line)
	if len(j.lines) > keepLines {
		j.lines = j.lines[len(j.lines)-keepLines:]
	}
	echo := j.echo
	j.mu.Unlock()
	if echo != nil {
		echo(line)
	}
}

func (j *Job) view() *JobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return &JobView{State: j.state, Progress: j.progress, Step: j.step, Log: slices.Clone(j.lines), Error: j.err}
}

func (j *Job) set(state string) {
	j.mu.Lock()
	j.state = state
	if state == Done || state == Failed || state == Canceled {
		j.ended = time.Now()
	}
	j.mu.Unlock()
}

// Manager installs the needs, one at a time (Homebrew can't run twice at once).
type Manager struct {
	Env   *Env
	Needs []Need
	// GOOS is the system the needs are picked for; runtime.GOOS when "".
	GOOS string
	// OnLog hears every line an install prints (agent-office deps shows them as they come).
	OnLog func(id, line string)
	// Catalog is the marketplace's presets (the built-in one when nil).
	Catalog *Catalog
	// CatalogURL is where a newer catalog comes from (remote.go, CatalogSource); none when "" or "off".
	CatalogURL string

	// cat guards Needs and Catalog, which a newer catalog replaces while the office runs.
	cat     sync.RWMutex
	fetched time.Time
	mu      sync.Mutex
	jobs    map[string]*Job
	queue   []string
	busy    bool
	checked map[string]checked
}

type checked struct {
	found Found
	at    time.Time
}

// checkFor is how long a check is believed: some run a command.
const checkFor = 3 * time.Second

// New is the setup of an office whose data is in dataDir, with the marketplace's catalog.
func New(env *Env) *Manager {
	m := &Manager{Env: env}
	m.UseCatalog(m.cached())
	return m
}

func (m *Manager) goos() string {
	if m.GOOS != "" {
		return m.GOOS
	}
	return runtime.GOOS
}

// mine is the needs for this system.
func (m *Manager) mine() []Need {
	m.cat.RLock()
	defer m.cat.RUnlock()
	var out []Need
	for _, n := range m.Needs {
		if len(n.OS) == 0 || slices.Contains(n.OS, m.goos()) {
			out = append(out, n)
		}
	}
	return out
}

func (m *Manager) need(id string) (Need, bool) {
	for _, n := range m.mine() {
		if n.ID == id {
			return n, true
		}
	}
	return Need{}, false
}

// found checks a need, or says what it said a moment ago.
func (m *Manager) found(n Need, fresh bool) Found {
	m.mu.Lock()
	c, ok := m.checked[n.ID]
	m.mu.Unlock()
	if ok && !fresh && time.Since(c.at) < checkFor {
		return c.found
	}
	f := n.Check(m.Env)
	m.mu.Lock()
	if m.checked == nil {
		m.checked = map[string]checked{}
	}
	m.checked[n.ID] = checked{f, time.Now()}
	m.mu.Unlock()
	return f
}

// List is every need on this computer and where it stands, but for the ones only a preset has.
func (m *Manager) List() []Item {
	var out []Item
	for _, it := range m.items() {
		if n, _ := m.need(it.ID); n.Pack == "" {
			out = append(out, it)
		}
	}
	return out
}

// items is every need on this computer, the presets' too, and where each stands.
func (m *Manager) items() []Item {
	needs := m.mine()
	out := make([]Item, 0, len(needs))
	ok := map[string]bool{}
	for _, n := range needs {
		f := m.found(n, false)
		ok[n.ID] = f.OK
		it := Item{ID: n.ID, Title: n.Title, Feature: n.Feature, Why: n.Why, Size: n.Size, Kind: n.Kind, Optional: n.Optional, Found: f, CanInstall: n.Install != nil, CanRemove: n.Remove != nil && f.OK, OpenLabel: n.OpenLabel}
		if f.OpenLabel != "" {
			it.OpenLabel = f.OpenLabel
		}
		m.mu.Lock()
		if j := m.jobs[n.ID]; j != nil {
			it.Job = j.view()
		}
		m.mu.Unlock()
		out = append(out, it)
	}
	// What can't be installed until something the person has to do is done.
	for i, it := range out {
		n, _ := m.need(it.ID)
		for _, a := range n.After {
			if pre, has := m.need(a); has && !ok[a] && pre.Install == nil && it.Found.Blocked == "" && !it.Found.OK {
				out[i].Found.Blocked = pre.Title + " first"
			}
		}
	}
	return out
}

// Missing is the needs that aren't met, optional ones too when optional.
func (m *Manager) Missing(optional bool) []Item {
	var out []Item
	for _, it := range m.List() {
		if !it.Found.OK && (optional || !it.Optional) {
			out = append(out, it)
		}
	}
	return out
}

// ErrUnknown is an id that isn't a need on this computer.
var ErrUnknown = errors.New("there's no such thing to set up here")

// Install queues the needs, and what each needs first, and starts on them. "all" is every missing
// need that isn't optional and isn't waiting on something the person has to do. A preset's id is
// what it installs when nothing is unticked.
func (m *Manager) Install(ids ...string) error {
	ids = m.expand(ids)
	if slices.Contains(ids, "all") {
		ids = nil
		for _, it := range m.Missing(false) {
			if it.CanInstall && it.Found.Blocked == "" {
				ids = append(ids, it.ID)
			}
		}
	}
	var order []string
	var add func(id string, depth int) error
	add = func(id string, depth int) error {
		n, ok := m.need(id)
		if !ok || depth > 5 {
			return fmt.Errorf("%w: %s", ErrUnknown, id)
		}
		for _, a := range n.After {
			if pre, has := m.need(a); has && pre.Install != nil && !m.found(pre, true).OK {
				if err := add(a, depth+1); err != nil {
					return err
				}
			}
		}
		if n.Install == nil {
			return fmt.Errorf("%s can't be installed from here: %s", n.Title, n.OpenLabel)
		}
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
		return nil
	}
	for _, id := range ids {
		if err := add(id, 0); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs == nil {
		m.jobs = map[string]*Job{}
	}
	for _, id := range order {
		if j := m.jobs[id]; j != nil && (j.state == Queued || j.state == Running) {
			continue
		}
		j := &Job{state: Queued, progress: -1}
		if on := m.OnLog; on != nil {
			j.echo = func(line string) { on(id, line) }
		}
		m.jobs[id] = j
		m.queue = append(m.queue, id)
	}
	if !m.busy && len(m.queue) > 0 {
		m.busy = true
		go m.work()
	}
	return nil
}

// work installs what's queued, in turn.
func (m *Manager) work() {
	for {
		m.mu.Lock()
		if len(m.queue) == 0 {
			m.busy = false
			m.mu.Unlock()
			return
		}
		id := m.queue[0]
		m.queue = m.queue[1:]
		j := m.jobs[id]
		if j.state == Canceled {
			m.mu.Unlock()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		j.mu.Lock()
		j.state, j.cancel = Running, cancel
		j.mu.Unlock()
		m.mu.Unlock()

		n, _ := m.need(id)
		var err error
		if blocked := m.blocked(n); blocked != "" {
			err = errors.New(blocked)
		} else {
			err = n.Install(ctx, m.Env, j)
		}
		stopped := ctx.Err() != nil
		cancel()
		switch {
		case stopped && err != nil:
			j.set(Canceled)
		case err != nil:
			j.mu.Lock()
			j.err = err.Error()
			j.mu.Unlock()
			j.Log("✕ " + err.Error())
			j.set(Failed)
		default:
			if f := m.found(n, true); !f.OK {
				j.mu.Lock()
				j.err = "It installed, but the office still can't find it" + suffix(f.Note)
				j.mu.Unlock()
				j.set(Failed)
			} else {
				j.Progress(1)
				j.set(Done)
			}
		}
		m.mu.Lock()
		delete(m.checked, id)
		m.mu.Unlock()
	}
}

// blocked is why a need can't be installed yet: what it needs first isn't there.
func (m *Manager) blocked(n Need) string {
	for _, a := range n.After {
		if pre, has := m.need(a); has && !m.found(pre, true).OK {
			return pre.Title + " has to be there first"
		}
	}
	return ""
}

func suffix(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

// Cancel stops an install, or takes it out of the queue.
func (m *Manager) Cancel(id string) {
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return
	}
	j.mu.Lock()
	state, cancel := j.state, j.cancel
	j.mu.Unlock()
	switch state {
	case Queued:
		j.set(Canceled)
	case Running:
		if cancel != nil {
			cancel()
		}
	}
}

// Open takes the person to where they do a need themselves.
func (m *Manager) Open(id string) error {
	n, ok := m.need(id)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, id)
	}
	if n.Open == nil {
		return fmt.Errorf("%s has nothing to open", n.Title)
	}
	m.mu.Lock()
	delete(m.checked, id)
	m.mu.Unlock()
	return n.Open(m.Env)
}

// Busy is whether anything is installing or waiting to.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.busy
}
