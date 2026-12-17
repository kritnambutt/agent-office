package office

// A floor's workers in the office: hiring them, their terminals, sending them home.
// Pull requests and the board agents come with their parts.

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/hive-deck/internal/chrome"
	"github.com/kritnambutt/hive-deck/internal/custom"
	"github.com/kritnambutt/hive-deck/internal/guard"
	"github.com/kritnambutt/hive-deck/internal/hands"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/pty"
	"github.com/kritnambutt/hive-deck/internal/webtools"
	"github.com/kritnambutt/hive-deck/internal/workers"
	"github.com/kritnambutt/hive-deck/internal/worktrees"
)

// typingGap is the least time between two 'term.typing' notes from one person in one terminal.
const typingGap = 500 * time.Millisecond

func init() {
	handle(map[string]handler{
		"worker.spawn":    workerSpawn,
		"worker.resume":   workerResume,
		"worker.kill":     workerKill,
		"worker.worktree": workerWorktree,
		"worker.rebuild":  workerRebuild,
		"worker.attach":   workerAttach,
		"worker.detach":   workerDetach,
		"worker.prompt":   workerPrompt,
		"term.input":      termInput,
		"term.typing":     termTyping,
		"term.resize":     termResize,
	})
}

// openWorkers opens a floor's workers, picking up those whose terminals outlived the last office.
func (o *Office) openWorkers(f *Floor) {
	f.workers = workers.New(workers.Options{
		Dir: f.dir, DataDir: f.def.dataDir(), AgentCmd: o.cfg.AgentCmd, AgentArgs: o.cfg.AgentArgs,
		DefaultProvider: string(f.project.DefaultProvider), Events: floorEvents{o, f}, DshProfile: o.cfg.DshProfile,
		HookURL: o.hookURL, Ledger: o.ledger, Guard: o.guardFor(f), Prompts: o.prompts, Gh: o.ghRunner(), RunAs: o.signins, SignedOut: o.signedOut, Wing: f.plan.wing, Full: o.machine.Full,
		Customize:  func() custom.Set { return custom.Load(custom.Dir(o.cfg.DataDir), custom.Dir(f.def.dataDir())) },
		CodeTools:  func() bool { return custom.CodeToolsOn(custom.Dir(o.cfg.DataDir), custom.Dir(f.def.dataDir())) },
		Hands:      func() bool { return hands.Enabled(o.cfg.DataDir) },
		Web:        func() bool { return webtools.Enabled(o.cfg.DataDir) },
		WebCookies: func() string { return webtools.Cookies(o.cfg.DataDir) },
		Browser:    func() bool { return chrome.Load(o.cfg.DataDir).On },
	})
	// The queue watches the workers from the first update on, as they wake at their desks.
	o.openQueue(f)
	o.openProjects(f)
	f.workers.Start()
}

// floorEvents passes what a floor's workers do on to the people in the office. Each comes on the
// workers' own goroutine, in order, and takes the office's lock as any message does.
type floorEvents struct {
	o *Office
	f *Floor
}

func (e floorEvents) Update(info protocol.WorkerInfo) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toFloor(e.f, protocol.WorkerUpdateMsg{T: "worker.update", Worker: info}, false)
	e.o.floorsChanged()
	e.f.queue.OnWorker(info)
	e.o.webhook.OnWorker(info, e.f.def.Name)
	e.o.push.OnWorker(info, e.f.def.Name)
	e.o.overviewChanged(info, false)
	e.f.meetings.OnWorker(info)
	e.f.dog.OnWorker(info)
	e.o.countWorkers()
	// Its turn ended, or whoever had its terminal open closed it: it may be free to go now, or to
	// hear what's wrong with its pull request.
	e.o.sendLandedHome(e.f)
	if info.Status != "working" && info.Status != "starting" {
		e.o.loopPulls(e.f)
	}
}

func (e floorEvents) Remove(id string, info protocol.WorkerInfo) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	// Sent home on a map that keeps workers (the castle locks them up, the station puts them out of
	// its airlock): it's kept, for good (a meeting's workers aren't sent home when it's over, just let go).
	gone := protocol.WorkerRemoveMsg{T: "worker.remove", WorkerId: id}
	if info.Id != "" && info.Meeting == nil && e.o.locksUp() {
		jail := e.f.toys.jail.Add(info, workers.WorkedMs(info, float64(time.Now().UnixMilli())))
		gone.Jail = &jail
	}
	e.o.toFloor(e.f, gone, false)
	e.o.floorsChanged()
	e.f.queue.OnWorkerGone(id)
	e.f.changes.Forget(id)
	e.o.webhook.OnWorkerGone(id)
	e.o.push.OnWorkerGone(id)
	e.o.overviewChanged(protocol.WorkerInfo{Id: id}, true)
	e.f.meetings.OnWorkerGone(id)
	e.f.dog.OnWorkerGone(id)
	e.o.countWorkers()
}

// Data is a terminal's output for the people who have it open. Anyone on a slow link skips it and
// gets a fresh snapshot once they've caught up (resync), rather than the office queueing it all.
func (e floorEvents) Data(id, data string, viewers []string) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	frame := encode(protocol.TermDataMsg{T: "term.data", WorkerId: id, Data: data})
	for _, c := range e.o.clients {
		if !slices.Contains(viewers, c.id) {
			continue
		}
		if c.stale[id] || c.box.waiting() > droppableBytes {
			c.stale[id] = true
		} else {
			c.send(frame, false)
		}
	}
}

func (e floorEvents) Screen(id string, f *pty.Frame) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toFloor(e.f, screenMsg(id, f), true)
}

func (e floorEvents) Toast(text, level string) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toastFloor(e.f, text, level)
}

func screenMsg(id string, f *pty.Frame) protocol.ScreenMsg {
	return protocol.ScreenMsg{T: "screen", WorkerId: id, Cols: float64(f.Cols), Rows: float64(f.Rows), Lines: f.Lines, Full: f.Full,
		Cursor: []float64{float64(f.Cursor[0]), float64(f.Cursor[1])}}
}

// screensOf sends c every running worker's whole screen on the floor they just came to.
func (o *Office) screensOf(c *Client, f *Floor) {
	if f == nil {
		return
	}
	screens := f.workers.FullScreens()
	for _, w := range f.workers.List() {
		if s, ok := screens[w.Id]; ok {
			o.sendTo(c, screenMsg(w.Id, s))
		}
	}
}

// workerFloor is the floor a worker sits on.
func (o *Office) workerFloor(id string) *Floor {
	for _, f := range o.floors {
		if _, ok := f.workers.Get(id); ok {
			return f
		}
	}
	return nil
}

// workerOf is a worker by id, with the floor it sits on.
func (o *Office) workerOf(id any) (*Floor, protocol.WorkerInfo, bool) {
	wid := str(id, 32)
	if f := o.workerFloor(wid); f != nil {
		info, ok := f.workers.Get(wid)
		return f, info, ok
	}
	return nil, protocol.WorkerInfo{}, false
}

// here is the floor c is on, or a word that they need to be on one.
func (o *Office) here(c *Client) *Floor {
	f := o.floorOf(c)
	if f == nil {
		o.warn(c, "Take the elevator to a floor first")
	}
	return f
}

// leftFloor: c is gone from floor was (to another, or out of the office); their terminals there close.
func (o *Office) leftFloor(c *Client, was *Floor) {
	if was != nil {
		was.workers.DetachAll(c.id)
		was.changes.UnwatchAll(c.id)
	}
	clear(c.attached)
	clear(c.typingAt)
	clear(c.stale)
}

var efforts = []string{"low", "medium", "high", "xhigh", "max"}

func workerSpawn(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	kind := "agent"
	if msg["kind"] == "shell" {
		kind = "shell"
	}
	provider := ""
	if p, has := msg["provider"]; kind == "agent" && has && p != nil {
		s, _ := p.(string)
		if !slices.Contains(f.project.AgentProviders, protocol.AgentProvider(s)) {
			o.warn(c, "Unknown agent provider")
			return
		}
		provider = s
	}
	// Workspaces across floors' projects come with their part of the port.
	if len(asList(msg["repos"])) > 0 {
		o.warn(c, "Working across repositories isn't in this office yet: hire the worker without other projects")
		return
	}
	h := workers.Hire{DeskID: str(msg["deskId"], 32), By: who, Prompt: str(msg["prompt"], 20000), Kind: kind, Provider: provider, Worktree: msg["worktree"] == true}
	// Checked against its provider's: a model that isn't one is turned down, not dropped.
	if m, ok := msg["model"]; ok {
		model := str(m, 257)
		h.Model = &model
	}
	if e, ok := msg["effort"].(string); ok && slices.Contains(efforts, e) {
		h.Effort = protocol.AgentEffort(e)
	}
	issue := 0
	if kind == "agent" {
		issue = issueOf(msg)
	}
	// Workers hired by an account run on its own sign-ins.
	h.Owner = c.accountID
	hire := func() {
		w, err := f.workers.Spawn(h)
		if err != "" {
			o.warn(c, err)
			return
		}
		text := who + " opened a shell at a desk"
		if kind == "agent" {
			text = who + " hired " + w.Name
			if issue > 0 {
				text += " for issue #" + strconv.Itoa(issue)
			} else if w.Prompt != nil {
				text += " with a task"
			}
		}
		o.toastFloor(f, text, "info")
		if issue > 0 {
			o.claimIssue(f, issue, c.accountID, func(e string) { o.warn(c, e) })
		}
	}
	signIn := ""
	if kind == "agent" {
		p := provider
		if p == "" {
			p = string(f.workers.OfficeDefault().Provider)
		}
		signIn = claudeFor(p)
	}
	o.withSignIn(c, signIn, func() {
		if h.Worktree {
			o.withFreshBase(c, f, hire)
		} else {
			hire()
		}
	}, nil)
}

// withFreshBase runs go once a worktree made on f would start from what's on GitHub now (see
// Trees.Fetch): right away when that was just fetched, else after a fetch, if c and the floor are
// still there. o.mu is held, and is again when go runs.
func (o *Office) withFreshBase(c *Client, f *Floor, run func()) {
	trees := f.workers.Trees()
	if !trees.Stale() {
		run()
		return
	}
	go func() {
		trees.Fetch()
		o.mu.Lock()
		defer o.mu.Unlock()
		if c.out || !slices.Contains(o.clients, c) || !slices.Contains(o.floors, f) {
			return
		}
		run()
	}()
}

func workerResume(o *Office, c *Client, msg Msg) {
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		o.warn(c, "No such worker")
		return
	}
	o.warn(c, f.workers.Resume(info.Id, ""))
}

var cleanupOf = map[any]worktrees.Cleanup{"keep": worktrees.Keep, "worktree": worktrees.Worktree, "all": worktrees.All}

func workerKill(o *Office, c *Client, msg Msg) {
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		return
	}
	// What its merged pull request delivered isn't work its worktree would lose.
	_, landed, _ := f.landed(info)
	// The worker leaves right away; its worktree is dealt with after that, and the outcome follows.
	gone, _ := f.workers.Kill(info.Id)
	o.toastFloor(f, c.peer.Name+" sent "+info.Name+" home", "info")
	o.afterHome(f, gone, cleanupOf[msg["cleanup"]], landed)
}

// afterHome deals with the worktree of a worker just sent home, off the office's lock, and tells
// the floor how that went: landed is the head of its merged pull request, which doesn't count as
// work its worktree would lose. o.mu is held.
func (o *Office) afterHome(f *Floor, info protocol.WorkerInfo, cleanup worktrees.Cleanup, landed string) {
	if info.Worktree == nil {
		return
	}
	go func() {
		note, err := f.workers.SendHome(info, cleanup, landed)
		o.mu.Lock()
		defer o.mu.Unlock()
		if note != "" {
			o.toastFloor(f, note, "info")
		}
		if err != "" {
			o.toastFloor(f, err, "warn")
		}
	}()
}

// workerWorktree answers what a worker's worktree holds, so whoever sends it home knows what
// deleting it would lose.
func workerWorktree(o *Office, c *Client, msg Msg) {
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		return
	}
	go func() {
		state := f.workers.InspectWorktree(info.Id)
		if state == nil {
			return
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		o.sendTo(c, protocol.ServerWorkerWorktreeMsg{T: "worker.worktree", WorkerId: info.Id, State: *state})
	}()
}

// workerRebuild puts a lost worker's worktree back and starts it again; with all, every worker on
// the floor whose worktree was deleted, this one first.
func workerRebuild(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		return
	}
	ids := []string{info.Id}
	if msg["all"] == true {
		for _, x := range f.workers.List() {
			if x.Lost != nil && x.Id != info.Id {
				ids = append(ids, x.Id)
			}
		}
	}
	go func() {
		var names, notes []string
		for _, id := range ids {
			x, ok := f.workers.Get(id)
			// Sent home meanwhile, or back already with one before it.
			if !ok || (id != info.Id && x.Lost == nil) {
				continue
			}
			rebuilt, note, err := f.workers.Rebuild(id)
			o.mu.Lock()
			switch {
			case err != "":
				o.warn(c, err)
			case !rebuilt:
				if note == "" {
					note = x.Name + "'s worktree is already there"
				}
				o.sendTo(c, protocol.ToastMsg{T: "toast", Text: note, Level: "info"})
			default:
				names = append(names, x.Name)
				if note != "" {
					notes = append(notes, note)
				}
			}
			o.mu.Unlock()
		}
		if len(names) == 0 {
			return
		}
		whose := names[0] + "'s worktree"
		if n := len(names); n > 1 {
			whose = "the worktrees of " + strings.Join(names[:n-1], ", ") + " and " + names[n-1]
		}
		text := "🌿 " + who + " rebuilt " + whose
		if len(notes) > 0 {
			text += " — " + strings.Join(notes, "; ")
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		o.toastFloor(f, text, "info")
	}()
}

func workerAttach(o *Office, c *Client, msg Msg) {
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		return
	}
	data, cols, rows, ok := f.workers.Attach(info.Id, c.id, c.peer.Name)
	if !ok {
		return
	}
	c.attached[info.Id] = true
	o.sendTo(c, protocol.TermSnapshotMsg{T: "term.snapshot", WorkerId: info.Id, Data: data, Cols: float64(cols), Rows: float64(rows)})
}

func workerDetach(o *Office, c *Client, msg Msg) {
	wid := str(msg["workerId"], 32)
	delete(c.attached, wid)
	delete(c.typingAt, wid)
	if f := o.workerFloor(wid); f != nil {
		f.workers.Detach(wid, c.id)
	}
}

func workerPrompt(o *Office, c *Client, msg Msg) {
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		o.warn(c, "No such worker")
		return
	}
	who := c.peer.Name
	err := f.workers.Prompt(info.Id, str(msg["prompt"], 20000), who)
	o.warn(c, err)
	if issue := issueOf(msg); err == "" && info.Kind == "agent" && issue > 0 {
		o.toastFloor(f, who+" handed issue #"+strconv.Itoa(issue)+" to "+info.Name, "info")
		o.claimIssue(f, issue, c.accountID, func(e string) { o.warn(c, e) })
	}
}

// issueOf is msg's issue when it's a whole number above 0, else 0.
func issueOf(msg Msg) int {
	if n, ok := msg["issue"].(float64); ok && n > 0 && n == float64(int64(n)) && n <= 1<<53 {
		return int(n)
	}
	return 0
}

func termInput(o *Office, c *Client, msg Msg) {
	wid, _ := msg["workerId"].(string)
	if !c.attached[wid] {
		return
	}
	if f := o.workerFloor(wid); f != nil {
		f.workers.Write(wid, str(msg["data"], 64*1024), c.peer.Name)
	}
}

// termTyping: everyone else in that terminal sees who's typing. A typist says so about once a second.
func termTyping(o *Office, c *Client, msg Msg) {
	_, info, ok := o.workerOf(msg["workerId"])
	now := time.Now()
	if !ok || !c.attached[info.Id] || now.Sub(c.typingAt[info.Id]) < typingGap {
		return
	}
	c.typingAt[info.Id] = now
	for _, x := range o.clients {
		if x.id != c.id && slices.Contains(info.ViewerIds, x.id) {
			o.sendTo(x, protocol.ServerTermTypingMsg{T: "term.typing", WorkerId: info.Id, Id: c.id})
		}
	}
}

func termResize(o *Office, c *Client, msg Msg) {
	wid, _ := msg["workerId"].(string)
	if !c.attached[wid] {
		return
	}
	if f := o.workerFloor(wid); f != nil {
		f.workers.Resize(wid, int(num(msg["cols"])), int(num(msg["rows"])))
	}
}

// resync sends a fresh snapshot of each terminal someone fell behind on, once they've caught up.
func (o *Office) resync() {
	for _, c := range o.clients {
		if len(c.stale) == 0 || c.box.waiting() > droppableBytes/8 {
			continue
		}
		for wid := range c.stale {
			if !c.attached[wid] {
				continue
			}
			if f := o.workerFloor(wid); f != nil {
				if data, cols, rows, ok := f.workers.Attach(wid, c.id, c.peer.Name); ok {
					o.sendTo(c, protocol.TermSnapshotMsg{T: "term.snapshot", WorkerId: wid, Data: data, Cols: float64(cols), Rows: float64(rows)})
				}
			}
		}
		clear(c.stale)
	}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// resyncLoop sends terminals afresh to whoever caught up, every second.
func (o *Office) resyncLoop(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		o.mu.Lock()
		o.resync()
		o.mu.Unlock()
	}
}

// guardFor is the rules a floor's workers' tool calls are checked against: the floor's own
// (guard.json in its data folder) first, then the office's.
func (o *Office) guardFor(f *Floor) *guard.Rules {
	files := []string{filepath.Join(f.def.dataDir(), guard.FileName)}
	if office := filepath.Join(o.cfg.DataDir, guard.FileName); office != files[0] {
		files = append(files, office)
	}
	return guard.Open(files...)
}
