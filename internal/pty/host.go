package pty

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sync"
	"time"
)

// The workers' terminal host: it owns every worker's terminal, so an office that restarts doesn't
// take Claude down with it. The office starts it detached (Client.startHost) as
//
//	agent-office ptyhost <socket> <info.json>
//
// and talks to it over a Unix socket that only its token opens. It keeps a copy of each screen so
// the next office gets the scrollback back, and ends everything once no office has come back
// for a while. It is src/server/ptyhost.ts, and speaks the same messages.

var (
	// How long terminals keep running with no office connected before the host gives up on it.
	orphanAfter = 30 * time.Minute
	// A host nobody connects to at all has nothing to do.
	unclaimedAfter = 30 * time.Second
	// How long stopping waits for terminals to end.
	stopGrace = 3 * time.Second
)

type session struct {
	id         string
	proc       *proc
	screen     *Screen
	cols, rows int
	// The connected office knows this one: its output goes there.
	attached bool
	exitCode *int
}

// officeConn is the connected office: what's sent to it queues, so a slow office never holds
// up a terminal.
type officeConn struct {
	c     net.Conn
	mu    sync.Mutex
	queue [][]byte
	wake  chan struct{}
}

func newOfficeConn(c net.Conn) *officeConn {
	o := &officeConn{c: c, wake: make(chan struct{}, 1)}
	go func() {
		for range o.wake {
			o.mu.Lock()
			q := o.queue
			o.queue = nil
			o.mu.Unlock()
			for _, b := range q {
				if _, err := c.Write(b); err != nil {
					_ = c.Close()
					return
				}
			}
		}
	}()
	return o
}

func (o *officeConn) send(m any) {
	o.mu.Lock()
	o.queue = append(o.queue, frame(m))
	o.mu.Unlock()
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Host is the running host.
type Host struct {
	token    string
	ln       net.Listener
	mu       sync.Mutex
	sessions map[string]*session
	office   *officeConn
	stopping bool
	idle     *time.Timer
	exit     chan int
	exitOnce sync.Once
}

// RunHost is `agent-office ptyhost <socket> <info.json>`: it serves until it has nothing left to
// do, and returns the process's exit code.
func RunHost(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: agent-office ptyhost <socket> <info.json>")
		return 2
	}
	h, err := StartHost(args[0], args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "pty host:", err)
		return 1
	}
	if h == nil {
		return 0 // another host serves this office
	}
	return h.Wait()
}

// StartHost listens on socketPath, unless another host already answers there (then it returns
// nil). The token is read from infoPath, which the office wrote.
func StartHost(socketPath, infoPath string) (*Host, error) {
	raw, err := os.ReadFile(infoPath)
	if err != nil {
		return nil, err
	}
	var info struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &info); err != nil || info.Token == "" {
		return nil, fmt.Errorf("%s: no token", infoPath)
	}
	if c, err := net.DialTimeout("unix", socketPath, time.Second); err == nil {
		_ = c.Close()
		return nil, nil
	}
	_ = os.Remove(socketPath) // left behind by a host that died
	ownerOnly()
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, err
	}
	h := &Host{token: info.Token, ln: ln, sessions: map[string]*session{}, exit: make(chan int, 1)}
	h.mu.Lock()
	h.idle = time.AfterFunc(unclaimedAfter, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.office == nil && h.live() == 0 {
			h.quit()
		}
	})
	h.mu.Unlock()
	go h.serve()
	return h, nil
}

// Wait blocks until the host is done, and returns the exit code it ends with.
func (h *Host) Wait() int {
	code := <-h.exit
	return code
}

// quit ends the host; h.mu is held.
func (h *Host) quit() {
	h.exitOnce.Do(func() {
		_ = h.ln.Close()
		for _, s := range h.sessions {
			s.screen.Close()
		}
		h.exit <- 0
	})
}

func (h *Host) serve() {
	for {
		c, err := h.ln.Accept()
		if err != nil {
			return
		}
		go h.handle(c)
	}
}

func (h *Host) handle(c net.Conn) {
	var me *officeConn
	_ = readMessages(c, func(m Msg) {
		if me != nil {
			h.mu.Lock()
			current := h.office == me
			h.mu.Unlock()
			if current {
				h.onMessage(m)
			}
			return
		}
		if m.T != "hello" || subtle.ConstantTimeCompare([]byte(m.Token), []byte(h.token)) != 1 {
			_ = c.Close()
			return
		}
		me = newOfficeConn(c)
		h.mu.Lock()
		// The newest office wins; an older connection still open is a restart that hasn't
		// finished dying.
		if h.office != nil {
			_ = h.office.c.Close()
		}
		h.office = me
		h.idle.Stop()
		ids := []string{}
		for id, s := range h.sessions {
			s.attached = false
			ids = append(ids, id)
		}
		me.send(readyMsg{T: "ready", Version: Protocol, Sessions: ids})
		h.mu.Unlock()
	})
	_ = c.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	if me == nil {
		return
	}
	close(me.wake)
	if h.office != me {
		return
	}
	h.office = nil
	for _, s := range h.sessions {
		s.attached = false
	}
	if !h.stopping {
		h.orphaned()
	}
}

func (h *Host) send(m any) {
	if h.office != nil {
		h.office.send(m)
	}
}

func (h *Host) live() int {
	n := 0
	for _, s := range h.sessions {
		if s.exitCode == nil {
			n++
		}
	}
	return n
}

func (h *Host) drop(s *session) {
	delete(h.sessions, s.id)
	s.screen.Close()
}

// orphaned: no office is connected. Wait for one to come back, but not forever.
func (h *Host) orphaned() {
	h.idle.Stop()
	if h.live() == 0 {
		h.quit()
		return
	}
	h.idle = time.AfterFunc(orphanAfter, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.stopAll()
	})
}

func (h *Host) stopAll() {
	h.stopping = true
	_ = h.ln.Close()
	n := 0
	for _, s := range h.sessions {
		if s.exitCode == nil {
			n++
			s.proc.kill()
		}
	}
	if n == 0 {
		h.quit()
		return
	}
	time.AfterFunc(stopGrace, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.quit()
	})
}

func (h *Host) spawn(id string, o SpawnOpts) {
	cols, rows := max(o.Cols, 1), max(o.Rows, 1)
	s := &session{id: id, screen: NewScreen(cols, rows), cols: cols, rows: rows, attached: true}
	if o.Prelude != "" {
		s.screen.Write([]byte(o.Prelude))
	}
	h.sessions[id] = s
	p, err := startProc(o, func(data string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		// The screen takes it in at once, so an attach's snapshot holds everything sent before.
		s.screen.Write([]byte(data))
		if s.attached {
			h.send(Msg{T: "data", ID: id, Data: data})
		}
	}, func(code int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		s.exitCode = intp(code)
		if s.attached {
			h.send(Msg{T: "exit", ID: id, ExitCode: intp(code)})
			h.drop(s)
		}
		if live := h.live(); (h.stopping || h.office == nil) && live == 0 {
			h.quit()
		}
	})
	if err != nil {
		h.drop(s)
		h.send(Msg{T: "exit", ID: id, ExitCode: intp(-1), Error: err.Error()})
		return
	}
	s.proc = p
	h.send(Msg{T: "spawned", ID: id, Pid: p.pid})
}

// attach hands a running terminal to the office: a snapshot of it so far, then its output as it
// comes.
func (h *Host) attach(id string) {
	s := h.sessions[id]
	if s == nil || s.exitCode != nil || s.proc == nil {
		if s != nil {
			h.drop(s)
		}
		h.send(Msg{T: "gone", ID: id})
		return
	}
	s.attached = true
	h.send(attachedMsg{T: "attached", ID: id, Pid: s.proc.pid, Cols: s.cols, Rows: s.rows, Busy: s.screen.Busy(), Title: s.screen.Title(), Snapshot: s.screen.Snapshot()})
}

func (h *Host) onMessage(m Msg) {
	h.mu.Lock()
	switch m.T {
	case "spawn":
		if !h.stopping && m.Opts != nil && m.ID != "" && h.sessions[m.ID] == nil {
			h.spawn(m.ID, *m.Opts)
		}
	case "attach":
		h.attach(m.ID)
	case "write":
		if s := h.sessions[m.ID]; s != nil && s.proc != nil && s.exitCode == nil {
			p := s.proc
			h.mu.Unlock()
			p.write(m.Data) // may wait for room: never with the lock held
			return
		}
	case "resize":
		if s := h.sessions[m.ID]; s != nil && s.proc != nil && s.exitCode == nil && m.Cols > 0 && m.Rows > 0 {
			if s.proc.resize(m.Cols, m.Rows) == nil {
				s.screen.Resize(m.Cols, m.Rows)
				s.cols, s.rows = m.Cols, m.Rows
			}
		}
	case "kill":
		if s := h.sessions[m.ID]; s != nil {
			if s.exitCode != nil {
				h.drop(s)
			} else if s.proc != nil {
				s.proc.kill()
			}
		}
	case "stop":
		h.stopAll()
	}
	h.mu.Unlock()
}
