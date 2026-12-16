package office

// A floor's workers in the office: hiring them, their terminals, sending them home
// (src/server/ws/handlers/workers.ts, and what src/server/floor.ts passes on from its WorkerManager).
// Worktrees, pull requests, the board agents and issues handed to workers come with their parts.

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/kritnambutt/agent-office/internal/guard"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/pty"
	"github.com/kritnambutt/agent-office/internal/workers"
)

// typingGap is the least time between two 'term.typing' notes from one person in one terminal.
const typingGap = 500 * time.Millisecond

func init() {
	handle(map[string]handler{
		"worker.spawn":  workerSpawn,
		"worker.resume": workerResume,
		"worker.kill":   workerKill,
		"worker.attach": workerAttach,
		"worker.detach": workerDetach,
		"worker.prompt": workerPrompt,
		"term.input":    termInput,
		"term.typing":   termTyping,
		"term.resize":   termResize,
	})
}

// openWorkers opens a floor's workers, picking up those whose terminals outlived the last office.
func (o *Office) openWorkers(f *Floor) {
	f.workers = workers.New(workers.Options{
		Dir: f.dir, DataDir: f.def.dataDir(), AgentCmd: o.cfg.AgentCmd, AgentArgs: o.cfg.AgentArgs,
		DefaultProvider: string(f.project.DefaultProvider), Events: floorEvents{o, f}, DshProfile: o.cfg.DshProfile,
		HookURL: o.hookURL, Ledger: o.ledger, Guard: o.guardFor(f),
	})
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
}

func (e floorEvents) Remove(id string, _ protocol.WorkerInfo) {
	e.o.mu.Lock()
	defer e.o.mu.Unlock()
	e.o.toFloor(e.f, protocol.WorkerRemoveMsg{T: "worker.remove", WorkerId: id}, false)
	e.o.floorsChanged()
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
	// Worktrees, and workspaces across floors' projects, come with their part of the port.
	if msg["worktree"] == true || len(asList(msg["repos"])) > 0 {
		o.warn(c, "Worktrees aren't in this office yet: hire the worker without one")
		return
	}
	h := workers.Hire{DeskID: str(msg["deskId"], 32), By: who, Prompt: str(msg["prompt"], 20000), Kind: kind, Provider: provider}
	// Checked against its provider's: a model that isn't one is turned down, not dropped.
	if m, ok := msg["model"]; ok {
		model := str(m, 257)
		h.Model = &model
	}
	if e, ok := msg["effort"].(string); ok && slices.Contains(efforts, e) {
		h.Effort = protocol.AgentEffort(e)
	}
	w, err := f.workers.Spawn(h)
	if err != "" {
		o.warn(c, err)
		return
	}
	text := who + " opened a shell at a desk"
	if kind == "agent" {
		text = who + " hired " + w.Name
		if w.Prompt != nil {
			text += " with a task"
		}
	}
	o.toastFloor(f, text, "info")
}

func workerResume(o *Office, c *Client, msg Msg) {
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		o.warn(c, "No such worker")
		return
	}
	o.warn(c, f.workers.Resume(info.Id, ""))
}

func workerKill(o *Office, c *Client, msg Msg) {
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		return
	}
	f.workers.Kill(info.Id)
	o.toastFloor(f, c.peer.Name+" sent "+info.Name+" home", "info")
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
	o.warn(c, f.workers.Prompt(info.Id, str(msg["prompt"], 20000), c.peer.Name))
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
