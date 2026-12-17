package pty

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Workers' terminals live in the host (Host), not in the office: when the office restarts (a
// self-upgrade, a crash), Claude keeps working there and the next office picks every terminal
// back up where it was. Without a host, terminals run in the office and end with it.

// Exit is how a terminal's program ended.
type Exit struct {
	Code int
	// It never started.
	Error string
	// The host went away under it; the program is gone.
	Lost bool
}

// Proc is a worker's terminal, wherever it runs.
type Proc interface {
	// ID is its session in the host, which outlives the office; "" when it ends with the office.
	ID() string
	Pid() int
	Write(data string)
	Resize(cols, rows int)
	Kill()
	// OnData gets its output; what came before the first OnData is handed to it then.
	OnData(func(data string))
	// OnExit is called once, when it ends (at once if it has).
	OnExit(func(Exit))
	// Subscribe installs both callbacks and returns any output and exit that were already
	// buffered. The caller can apply them while holding its own lock before live delivery.
	Subscribe(onData func(string), onExit func(Exit)) (buffered []string, exited *Exit)
}

// Adopted is a terminal the host was still running when the office came back.
type Adopted struct {
	Proc       Proc
	Cols, Rows int
	// Claude's last OSC 9;4 progress report.
	Busy  bool
	Title string
	// Scrollback and screen, to replay into a fresh terminal.
	Snapshot string
}

// events is what Proc implementations share: output held until someone listens, and the exit.
type events struct {
	mu     sync.Mutex
	data   []func(string)
	exits  []func(Exit)
	held   []string
	exited *Exit
}

func (e *events) Subscribe(onData func(string), onExit func(Exit)) ([]string, *Exit) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.data = append(e.data, onData)
	e.exits = append(e.exits, onExit)
	held := e.held
	e.held = nil
	return held, e.exited
}

func (e *events) OnData(cb func(string)) {
	e.mu.Lock()
	e.data = append(e.data, cb)
	held := e.held
	e.held = nil
	e.mu.Unlock()
	for _, d := range held {
		cb(d)
	}
}

func (e *events) OnExit(cb func(Exit)) {
	e.mu.Lock()
	e.exits = append(e.exits, cb)
	exited := e.exited
	e.mu.Unlock()
	if exited != nil {
		cb(*exited)
	}
}

func (e *events) emitData(d string) {
	e.mu.Lock()
	cbs := e.data
	if len(cbs) == 0 {
		e.held = append(e.held, d)
	}
	e.mu.Unlock()
	for _, cb := range cbs {
		cb(d)
	}
}

func (e *events) emitExit(x Exit) {
	e.mu.Lock()
	if e.exited != nil {
		e.mu.Unlock()
		return
	}
	e.exited = &x
	cbs := e.exits
	e.mu.Unlock()
	for _, cb := range cbs {
		cb(x)
	}
}

// remote is a terminal in the host.
type remote struct {
	events
	id   string
	pid  int
	host *Client
}

func (r *remote) ID() string { return r.id }
func (r *remote) Pid() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pid
}
func (r *remote) Write(data string) { r.host.send(Msg{T: "write", ID: r.id, Data: data}) }
func (r *remote) Resize(cols, rows int) {
	r.host.send(Msg{T: "resize", ID: r.id, Cols: cols, Rows: rows})
}
func (r *remote) Kill() { r.host.send(Msg{T: "kill", ID: r.id}) }

// local is a terminal in the office's own process.
type local struct {
	events
	p *proc
}

func (l *local) ID() string            { return "" }
func (l *local) Pid() int              { return l.p.pid }
func (l *local) Write(data string)     { l.p.write(data) }
func (l *local) Resize(cols, rows int) { _ = l.p.resize(cols, rows) }
func (l *local) Kill()                 { l.p.kill() }

func spawnLocal(o SpawnOpts) (Proc, error) {
	l := &local{}
	p, err := startProc(o, l.emitData, func(code int) { l.emitExit(Exit{Code: code}) })
	if err != nil {
		return nil, err
	}
	l.p = p
	return l, nil
}

// Client is the office's side of the host.
type Client struct {
	dataDir    string
	socketPath string
	infoPath   string
	onLost     func()
	// Exe runs the host: this binary, with `ptyhost` (a test sets another).
	Exe []string

	mu        sync.Mutex
	conn      net.Conn
	wmu       sync.Mutex
	ptys      map[string]*remote
	attaching map[string]chan *Msg
	// Sessions the host already had when the office connected, not yet claimed by a worker.
	unclaimed map[string]bool
	// Leaving on purpose: the connection closing is not the host dying.
	leaving bool
}

// NewClient is the office's side of the host that keeps dataDir's terminals. onLost is called if
// the host dies; terminals then run in the office.
func NewClient(dataDir string, onLost func()) *Client {
	c := &Client{dataDir: dataDir, onLost: onLost, infoPath: filepath.Join(dataDir, "pty-host.json"), ptys: map[string]*remote{}, attaching: map[string]chan *Msg{}, unclaimed: map[string]bool{}}
	// Unix socket paths are capped at about 104 bytes; a deep project falls back to the temp dir.
	c.socketPath = filepath.Join(dataDir, "pty.sock")
	if len(c.socketPath) >= 100 {
		sum := sha256.Sum256([]byte(dataDir))
		c.socketPath = filepath.Join(os.TempDir(), "agent-office-"+hex.EncodeToString(sum[:])[:16]+".sock")
	}
	// A test binary isn't the office: run as a host it would run its tests again. A test that wants
	// a host sets Exe itself.
	if exe, err := os.Executable(); err == nil && !testing.Testing() {
		c.Exe = []string{exe, "ptyhost"}
	}
	return c
}

// Hosted reports whether terminals run in the host.
func (c *Client) Hosted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

// Connect finds the host this office left running, or starts one. False when there is no host to
// be had: terminals then run in the office.
func (c *Client) Connect() bool {
	if runtime.GOOS == "windows" || len(c.Exe) == 0 {
		return false
	}
	conn, version, sessions := c.hello()
	if conn != nil && version != Protocol {
		// A host from another build: its terminals go (workers resume their conversations).
		_, _ = conn.Write(frame(Msg{T: "stop"}))
		if u, ok := conn.(*net.UnixConn); ok {
			_ = u.CloseWrite()
		}
		// Wait for it to go, but not long.
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 1<<16)
		for {
			if _, err := conn.Read(buf); err != nil {
				break
			}
		}
		_ = conn.Close()
		conn = nil
	}
	if conn == nil {
		if err := c.startHost(); err != nil {
			return false
		}
		for deadline := time.Now().Add(10 * time.Second); conn == nil && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
			conn, _, sessions = c.hello()
		}
	}
	if conn == nil {
		return false
	}
	c.mu.Lock()
	c.conn = conn
	c.leaving = false
	c.unclaimed = map[string]bool{}
	for _, id := range sessions {
		c.unclaimed[id] = true
	}
	c.mu.Unlock()
	go func() {
		_ = readMessages(conn, c.onMessage)
		c.onClose(conn)
	}()
	return true
}

// Spawn starts a terminal: in the host when there is one, else in the office.
func (c *Client) Spawn(o SpawnOpts) (Proc, error) {
	c.mu.Lock()
	if c.conn == nil {
		c.mu.Unlock()
		return spawnLocal(o)
	}
	id := randomID()
	r := &remote{id: id, host: c}
	c.ptys[id] = r
	c.mu.Unlock()
	c.send(Msg{T: "spawn", ID: id, Opts: &o})
	return r, nil
}

// Attach picks up a terminal from before the restart; nil if the host no longer has it running.
func (c *Client) Attach(id string) *Adopted {
	c.mu.Lock()
	if c.conn == nil || !c.unclaimed[id] {
		c.mu.Unlock()
		return nil
	}
	delete(c.unclaimed, id)
	r := &remote{id: id, host: c}
	c.ptys[id] = r
	ch := make(chan *Msg, 1)
	c.attaching[id] = ch
	c.mu.Unlock()
	c.send(Msg{T: "attach", ID: id})
	var m *Msg
	select {
	case m = <-ch:
	// The office waits on this before it opens its doors: never for long.
	case <-time.After(5 * time.Second):
	}
	c.mu.Lock()
	delete(c.attaching, id)
	if m == nil || m.T != "attached" {
		delete(c.ptys, id)
		c.mu.Unlock()
		// Its worker resumes the conversation afresh; the old program mustn't carry on beside it.
		c.send(Msg{T: "kill", ID: id})
		return nil
	}
	c.mu.Unlock()
	r.mu.Lock()
	r.pid = m.Pid
	r.mu.Unlock()
	return &Adopted{Proc: r, Cols: m.Cols, Rows: m.Rows, Busy: m.Busy, Title: m.Title, Snapshot: m.Snapshot}
}

// KillUnclaimed ends the host's terminals that no worker claimed (their worker was sent home
// meanwhile).
func (c *Client) KillUnclaimed() {
	c.mu.Lock()
	ids := c.unclaimed
	c.unclaimed = map[string]bool{}
	c.mu.Unlock()
	for id := range ids {
		c.send(Msg{T: "kill", ID: id})
	}
}

// Detach: the office is restarting, so every terminal is left running in the host for the next.
func (c *Client) Detach() { c.leave(nil) }

// Stop: the office is closing for good, so the host ends every terminal and exits.
func (c *Client) Stop() { c.leave(&Msg{T: "stop"}) }

func (c *Client) leave(last *Msg) {
	c.mu.Lock()
	c.leaving = true
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return
	}
	if last != nil {
		c.send(*last)
	}
	_ = conn.Close()
}

func (c *Client) send(m Msg) {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, _ = conn.Write(frame(m))
}

func (c *Client) onMessage(m Msg) {
	c.mu.Lock()
	r := c.ptys[m.ID]
	switch m.T {
	case "spawned":
		c.mu.Unlock()
		if r != nil {
			r.mu.Lock()
			r.pid = m.Pid
			r.mu.Unlock()
		}
		return
	case "attached", "gone":
		if ch := c.attaching[m.ID]; ch != nil {
			delete(c.attaching, m.ID)
			ch <- &m
		}
	case "exit":
		delete(c.ptys, m.ID)
		c.mu.Unlock()
		if r != nil {
			code := -1
			if m.ExitCode != nil {
				code = *m.ExitCode
			}
			r.emitExit(Exit{Code: code, Error: m.Error})
		}
		return
	case "data":
		c.mu.Unlock()
		if r != nil {
			r.emitData(m.Data)
		}
		return
	}
	c.mu.Unlock()
}

func (c *Client) onClose(conn net.Conn) {
	c.mu.Lock()
	if c.conn != conn {
		c.mu.Unlock()
		return
	}
	c.conn = nil
	for id, ch := range c.attaching {
		delete(c.attaching, id)
		ch <- nil
	}
	if c.leaving {
		c.mu.Unlock()
		return
	}
	// The host died (killed, crashed). From here on terminals run in the office.
	lost := c.ptys
	c.ptys = map[string]*remote{}
	c.mu.Unlock()
	if c.onLost != nil {
		c.onLost()
	}
	for _, r := range lost {
		r.emitExit(Exit{Code: -1, Lost: true})
	}
}

// hello connects and says hello with the saved token: the connection, the host's protocol and
// its sessions, or nil if no host answers.
func (c *Client) hello() (net.Conn, int, []string) {
	raw, err := os.ReadFile(c.infoPath)
	if err != nil {
		return nil, 0, nil
	}
	var info struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return nil, 0, nil
	}
	conn, err := net.DialTimeout("unix", c.socketPath, 3*time.Second)
	if err != nil {
		return nil, 0, nil
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write(frame(Msg{T: "hello", Token: info.Token})); err != nil {
		_ = conn.Close()
		return nil, 0, nil
	}
	// Read the ready line a byte at a time, so nothing after it is taken from the connection.
	var line []byte
	b := make([]byte, 1)
	for {
		if _, err := conn.Read(b); err != nil {
			_ = conn.Close()
			return nil, 0, nil
		}
		if b[0] == '\n' {
			var m struct {
				T        string `json:"t"`
				Version  int    `json:"version"`
				Sessions any    `json:"sessions"`
			}
			if json.Unmarshal(line, &m) == nil && m.T == "ready" {
				_ = conn.SetDeadline(time.Time{})
				var ids []string
				if list, ok := m.Sessions.([]any); ok {
					for _, v := range list {
						if s, ok := v.(string); ok {
							ids = append(ids, s)
						}
					}
				}
				return conn, m.Version, ids
			}
			line = line[:0]
			continue
		}
		line = append(line, b[0])
	}
}

// startHost starts a host, detached so that it outlives the office and never sees its Ctrl+C.
func (c *Client) startHost() error {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	info, _ := json.Marshal(map[string]string{"token": hex.EncodeToString(b)})
	if err := os.WriteFile(c.infoPath, info, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(c.infoPath, 0o600)
	log, err := os.OpenFile(filepath.Join(c.dataDir, "pty-host.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(c.Exe[0], append(append([]string{}, c.Exe[1:]...), c.socketPath, c.infoPath)...)
	cmd.Stderr = log
	cmd.Dir = c.dataDir
	cmd.SysProcAttr = detached()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
