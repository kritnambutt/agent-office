package dsh

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const controlTimeout = 30 * time.Second

// Launch is one run of a DSH worker.
type Launch struct {
	// File and Args are what to run: the configured dsh, or a login shell that finds it.
	File string
	Args []string
	Cwd  string
	Env  []string
	// Model and Effort are chosen for this worker, applied through session/set_config_option.
	Model, Effort string
	// Resume is the session to carry on, when there is one.
	Resume string
	// FirstPrompt is sent once the session is ready.
	FirstPrompt string
}

// Events are what a session tells its worker. They come in order, on a goroutine of the
// session's own, never while the session is locked.
type Events struct {
	// Output is ANSI text for the worker's terminal.
	Output func(text string)
	Status func(status protocol.WorkerStatus)
	// Action is what to act out now: "" for nothing.
	Action  func(action string)
	Usage   func(usage *protocol.Usage)
	Session func(id string)
	// Prompted is a prompt someone typed into the terminal, for the worker's task card.
	Prompted func(text string)
	// Exit: the process ended, with code -1 when it was killed or never ran. quiet marks a close the
	// office asked for.
	Exit func(code int, err string, quiet bool)
}

type permission struct {
	id      any
	options []Option
}

// Session is one DSH worker's ACP connection. It sends one prompt at a time (ACP allows one per
// session), answers permission requests from the person at the terminal, and draws every update
// into the worker's terminal through Events.Output.
type Session struct {
	launch Launch
	events Events

	mu            sync.Mutex
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	pending       map[int]func(any, error)
	nextID        int
	sessionID     string
	buffer        []byte
	line          string
	lineUnits     int
	permission    *permission
	configOptions []*Obj
	renderer      Renderer
	prompting     bool
	finished      bool
	closing       bool
	started       bool

	out    serial // events, in order
	writes serial // frames to the agent, in order
}

// New is a session that hasn't started.
func New(l Launch, e Events) *Session {
	return &Session{launch: l, events: e, pending: map[int]func(any, error){}, nextID: 100}
}

// ID is the session id the agent handed back.
func (s *Session) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionID
}

// Start runs the child and the ACP handshake. Everything after is driven by what it sends.
func (s *Session) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}
	s.started = true
	cmd := exec.Command(s.launch.File, s.launch.Args...)
	cmd.Dir, cmd.Env = s.launch.Cwd, s.launch.Env
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	stderr, err3 := cmd.StderrPipe()
	s.emit(func(e Events) { e.Status("starting") })
	if err := errors.Join(err1, err2, err3); err != nil {
		s.finish(-1, err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		s.finish(-1, err.Error())
		// The handshake heard nothing back, as it does in the Node office.
		s.output(notice("bad", "DeepSeek Harness did not answer initialize: the DeepSeek Harness process ended"))
		return
	}
	s.cmd, s.stdin = cmd, stdin

	var tail []byte
	errDone := make(chan struct{})
	go func() {
		defer close(errDone)
		buf := make([]byte, 4096)
		for {
			n, err := stderr.Read(buf)
			tail = append(tail, buf[:n]...)
			if len(tail) > maxText*4 {
				tail = tail[len(tail)-maxText*4:]
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		r := bufio.NewReaderSize(stdout, 64*1024)
		buf := make([]byte, 64*1024)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				s.mu.Lock()
				s.read(buf[:n])
				s.mu.Unlock()
			}
			if err != nil {
				break
			}
		}
		<-errDone
		werr := cmd.Wait()
		code := -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		} else if werr != nil {
			code = -1
		}
		msg := trim(lastChars(string(tail), maxText))
		s.mu.Lock()
		s.finish(code, msg)
		s.mu.Unlock()
	}()

	s.handshake()
}

// lastChars is the last n UTF-16 units of s, as slice(-n) keeps them.
func lastChars(s string, n int) string {
	rs := []rune(s)
	u := 0
	for i := len(rs) - 1; i >= 0; i-- {
		w := 1
		if rs[i] >= 0x10000 {
			w = 2
		}
		if u+w > n {
			return string(rs[i+1:])
		}
		u += w
	}
	return s
}

var (
	typedCSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	typedSS3 = regexp.MustCompile(`\x1bO[@-~]`)
)

// WriteInput is keystrokes from a browser: echoed, buffered to a line, submitted on Enter.
func (s *Session) WriteInput(data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished || !s.started {
		return
	}
	if data == "\x1b" {
		s.cancelTurn()
		return
	}
	// Arrow and function keys arrive as escape sequences: swallowed rather than typed in.
	cleaned := typedSS3.ReplaceAllString(typedCSI.ReplaceAllString(data, ""), "")
	// A browser sends each key on its own, so Enter is a lone "\r". Several characters at once are a
	// paste, and a blank line in a paste mustn't press the approval's Enter (allow once).
	burst := len([]rune(cleaned)) > 1
	echo := ""
	flushEcho := func() {
		if echo != "" {
			text := echo
			s.emit(func(e Events) { e.Output(text) })
		}
		echo = ""
	}
	for _, ch := range cleaned {
		switch {
		case ch == '\r' || ch == '\n':
			if burst && s.permission != nil && trim(s.line) == "" {
				continue
			}
			flushEcho()
			s.submitLine()
		case ch == 0x7f || ch == '\b':
			if s.line != "" {
				rs := []rune(s.line)
				last := rs[len(rs)-1]
				s.line = string(rs[:len(rs)-1])
				s.lineUnits -= units(string(last))
				echo += "\b \b"
			}
		case ch == 0x03:
			flushEcho()
			s.cancelTurn()
		case ch < ' ' || typedJunk.MatchString(string(ch)):
		case s.lineUnits < maxTyped:
			s.line += string(ch)
			s.lineUnits += units(string(ch))
			echo += string(ch)
		}
	}
	flushEcho()
}

// Prompt is a prompt from the office (the prompt box, the queue, a board agent): echoed, then sent.
func (s *Session) Prompt(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompt(text)
}

func (s *Session) prompt(text string) {
	clean := trim(crlf.ReplaceAllString(text, "\n"))
	if clean == "" {
		return
	}
	if s.prompting {
		s.output(notice("warn", "one prompt at a time — this turn is still running"))
		return
	}
	shown := strings.ReplaceAll(escapeText(bounded(clean, maxLine)), "\n", "\r\n  ")
	s.output(cBrand + bold + ">" + reset + " " + cText + shown + reset + "\r\n")
	s.sendPrompt(clean)
}

// CancelTurn is Escape or Ctrl+C. On an open approval it's the harness's Reject, which the tool
// records and the turn carries on around; a tool that offers no reject choice is cancelled
// outright. With no question open, it cancels the turn in flight.
func (s *Session) CancelTurn() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelTurn()
}

func (s *Session) cancelTurn() {
	if s.finished {
		return
	}
	if s.permission != nil {
		reject := rejectOption(s.permission.options)
		if reject != nil {
			s.answerPermission(reject.ID, false)
		} else {
			s.answerPermission("", true)
			s.notify("session/cancel", obj("sessionId", s.sid()))
		}
		return
	}
	if s.prompting {
		s.output("\r\n" + notice("quiet", "cancelled"))
		s.notify("session/cancel", obj("sessionId", s.sid()))
		return
	}
	s.line, s.lineUnits = "", 0
	s.output("\r\n")
}

// sid is the session id, or nothing (left out of what's sent) before there is one.
func (s *Session) sid() any {
	if s.sessionID == "" {
		return nil
	}
	return s.sessionID
}

// Close sends it home: closes the session quietly, then ends the child.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.finished {
		return
	}
	s.closing = true
	if s.sessionID != "" {
		// session/close is a request, but nothing waits on it: the child goes either way.
		s.nextID++
		s.send(obj("jsonrpc", "2.0", "id", s.nextID, "method", "session/close", "params", obj("sessionId", s.sessionID)))
	}
	cmd := s.cmd
	time.AfterFunc(500*time.Millisecond, func() { terminate(cmd) })
}

func terminate(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if runtime.GOOS == "windows" {
		_ = cmd.Process.Kill()
	} else {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
}

// --- the handshake, and everything the agent sends back ---------------------------------------

func (s *Session) handshake() {
	params := obj(
		"protocolVersion", 1,
		"clientCapabilities", obj("fs", obj("readTextFile", false, "writeTextFile", false)),
		"clientInfo", obj("name", "agent-office", "version", "0.1.0"),
	)
	s.request("initialize", params, controlTimeout, func(_ any, err error) {
		if err != nil {
			s.fail("DeepSeek Harness did not answer initialize: " + err.Error())
			return
		}
		// Only this worker's own session is carried on: every desk without a worktree shares the
		// checkout, so "the newest session in this directory" may be another worker's.
		ready := func() {
			s.applyChoices(func() {
				if s.launch.FirstPrompt != "" {
					s.prompt(s.launch.FirstPrompt)
				} else {
					s.emit(func(e Events) { e.Status("idle") })
				}
			})
		}
		fresh := func() {
			s.newSession(func(ok bool) {
				if ok {
					ready()
				}
			})
		}
		if s.launch.Resume != "" {
			s.tryResume(s.launch.Resume, func(ok bool) {
				if ok {
					ready()
				} else {
					fresh()
				}
			})
		} else {
			fresh()
		}
	})
}

func (s *Session) newSession(then func(bool)) {
	s.request("session/new", obj("cwd", s.launch.Cwd, "mcpServers", []any{}), controlTimeout, func(result any, err error) {
		if err == nil {
			id := str(rec(result).at("sessionId"))
			if id == "" {
				err = errors.New("session/new returned no session id")
			} else {
				s.adopt(id, rec(result).at("configOptions"))
				s.output(notice("info", "DeepSeek Harness ready"))
				then(true)
				return
			}
		}
		s.fail("DeepSeek Harness could not start a session: " + err.Error())
		then(false)
	})
}

func (s *Session) tryResume(id string, then func(bool)) {
	s.request("session/resume", obj("sessionId", id, "cwd", s.launch.Cwd, "mcpServers", []any{}), controlTimeout, func(result any, err error) {
		if err != nil {
			s.output(notice("quiet", "could not resume session "+id+": "+oneLine(err.Error(), 200)))
			then(false)
			return
		}
		s.adopt(id, rec(result).at("configOptions"))
		s.output(notice("info", "resumed session "+id))
		then(true)
	})
}

func (s *Session) adopt(id string, configOptions any) {
	s.sessionID = id
	s.configOptions = recs(configOptions)
	s.emit(func(e Events) { e.Session(id) })
}

func recs(v any) []*Obj {
	a, _ := v.([]any)
	out := []*Obj{}
	for _, x := range a {
		if o := rec(x); o != nil {
			out = append(out, o)
		}
	}
	return out
}

// applyChoices sets the model and reasoning effort chosen for this worker, if the live catalog
// offers them.
func (s *Session) applyChoices(then func()) {
	effort := func() {
		if s.launch.Effort != "" {
			s.setConfig("reasoning_effort", Effort(s.launch.Effort), then)
		} else {
			then()
		}
	}
	if s.launch.Model != "" {
		s.setConfig("model", s.launch.Model, effort)
	} else {
		effort()
	}
}

func (s *Session) setConfig(configID, wanted string, then func()) {
	var option *Obj
	for _, o := range s.configOptions {
		if str(o.at("id")) == configID {
			option = o
			break
		}
	}
	if option == nil {
		s.output(notice("quiet", "the harness advertises no "+configID+"; keeping the profile default"))
		then()
		return
	}
	value := ResolveConfigValue(wanted, option)
	s.request("session/set_config_option", obj("sessionId", s.sid(), "configId", configID, "value", value), controlTimeout, func(result any, err error) {
		if err != nil {
			// A stale saved model mustn't fail the launch: the profile default stays in force.
			s.output(notice("warn", configID+` "`+oneLine(wanted, 120)+`" was not accepted (`+oneLine(err.Error(), 160)+"); keeping the profile default"))
		} else {
			if options, ok := rec(result).at("configOptions").([]any); ok {
				s.configOptions = recs(options)
			}
			s.output(notice("quiet", configID+" → "+oneLine(value, 160)))
		}
		then()
	})
}

func (s *Session) sendPrompt(clean string) {
	if s.sessionID == "" {
		s.output(notice("bad", "no session to prompt yet"))
		return
	}
	s.prompting = true
	s.emit(func(e Events) { e.Status("working") })
	params := obj("sessionId", s.sessionID, "prompt", []any{obj("type", "text", "text", clean)})
	s.request("session/prompt", params, 0, func(result any, err error) {
		s.prompting = false
		if err != nil {
			s.output(s.renderer.EndTurn("Failed"))
			s.output(notice("bad", "prompt failed: "+oneLine(err.Error(), 300)))
		} else {
			stop := str(rec(result).at("stopReason"))
			outcome := "Worked"
			if stop == "cancelled" {
				outcome = "Stopped"
			}
			s.output(s.renderer.EndTurn(outcome))
			s.emit(func(e Events) { e.Action("") })
			// "Worked" and "Stopped" are the harness's own words for those two endings.
			if stop != "" && stop != "end_turn" && stop != "cancelled" {
				s.output(notice("quiet", oneLine(stop, 80)))
			}
			s.emit(func(e Events) { e.Status("done") })
			return
		}
		s.emit(func(e Events) { e.Action("") })
		s.emit(func(e Events) { e.Status("done") })
	})
}

func (s *Session) submitLine() {
	text := s.line
	s.line, s.lineUnits = "", 0
	s.output("\r\n")
	if p := s.permission; p != nil {
		// Enter on an empty line is the harness's Allow once; a number picks a listed choice.
		if trim(text) == "" {
			if once := allowOption(p.options); once != nil {
				s.answerPermission(once.ID, false)
			} else {
				s.output(notice("warn", "no allow-once choice here: type a listed number, or Esc"))
			}
			return
		}
		if pick := PermissionChoice(text, p.options); pick != nil {
			s.answerPermission(pick.ID, false)
			return
		}
		s.output(notice("warn", "Enter allows once, Esc rejects, or type a listed number"))
		return
	}
	if clean := trim(text); clean != "" {
		// The office sees the prompts it sends itself; this one came from the terminal, so it's told.
		s.emit(func(e Events) { e.Prompted(clean) })
		s.sendPrompt(clean)
	}
}

func (s *Session) answerPermission(optionID string, cancelled bool) {
	p := s.permission
	if p == nil {
		return
	}
	s.permission = nil
	outcome := obj("outcome", "cancelled")
	label := "permission cancelled"
	if !cancelled && optionID != "" {
		outcome = obj("outcome", "selected", "optionId", optionID)
		label = "permission answered: " + oneLine(optionID, 80)
	}
	s.send(obj("jsonrpc", "2.0", "id", p.id, "result", obj("outcome", outcome)))
	s.output(notice("quiet", label))
	// Answering a prompt's question puts the turn back to work; answering autonomous work leaves
	// the session ready for the next prompt.
	status := protocol.WorkerStatus("idle")
	if s.prompting {
		status = "working"
	}
	s.emit(func(e Events) { e.Status(status) })
}

func (s *Session) onPermission(id, params any) {
	options := PermissionOptions(params)
	s.permission = &permission{id: id, options: options}
	toolCallID := str(rec(rec(params).at("toolCall")).at("toolCallId"))
	s.output(RenderPermission(params, options, s.renderer.ToolDetail(toolCallID)))
	s.emit(func(e Events) { e.Status("needs_input") })
}

func (s *Session) onUpdate(params any) {
	r := s.renderer.Render(rec(params).at("update"))
	if r.Text != "" {
		s.output(r.Text)
	}
	if r.Usage != nil {
		u := r.Usage
		s.emit(func(e Events) { e.Usage(u) })
	}
	if r.Action != "" {
		a := r.Action
		s.emit(func(e Events) { e.Action(a) })
	}
}

// --- framing ----------------------------------------------------------------------------------

func (s *Session) read(chunk []byte) {
	s.buffer = append(s.buffer, chunk...)
	for {
		nl := bytes.IndexByte(s.buffer, '\n')
		if nl < 0 {
			break
		}
		frame := trim(string(s.buffer[:nl]))
		s.buffer = s.buffer[nl+1:]
		if frame == "" {
			continue
		}
		message, err := parse([]byte(frame))
		if err != nil {
			s.output(notice("quiet", "unreadable ACP frame"))
			continue
		}
		s.dispatch(message)
	}
	// A frame that never ends isn't a frame: drop it rather than grow without bound.
	if len(s.buffer) > maxFrame {
		s.buffer = nil
		s.output(notice("quiet", "oversized ACP frame dropped"))
	}
}

func (s *Session) dispatch(message any) {
	m := rec(message)
	if m == nil {
		return
	}
	method := str(m.at("method"))
	id := m.at("id")
	if method != "" && id != nil {
		if method == "session/request_permission" {
			s.onPermission(id, m.at("params"))
		} else {
			s.send(obj("jsonrpc", "2.0", "id", id, "error", obj("code", -32601, "message", "unsupported: "+method)))
		}
		return
	}
	if method != "" {
		if method == "session/update" {
			s.onUpdate(m.at("params"))
		}
		return
	}
	n, ok := id.(float64)
	if !ok || n != math.Trunc(n) {
		return
	}
	waiter := s.pending[int(n)]
	if waiter == nil {
		return
	}
	delete(s.pending, int(n))
	if e := m.at("error"); truthy(e) {
		msg := "unknown error"
		if t := str(rec(e).at("message")); t != "" {
			msg = t
		}
		waiter(nil, errors.New(msg))
	} else {
		waiter(m.at("result"), nil)
	}
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

// request sends a request; done runs with the answer, with s.mu held. A timeout of 0 waits as long
// as it takes.
func (s *Session) request(method string, params any, timeout time.Duration, done func(any, error)) {
	if s.cmd == nil || s.finished {
		done(nil, errors.New("the DeepSeek Harness process is not running"))
		return
	}
	s.nextID++
	id := s.nextID
	s.pending[id] = done
	s.send(obj("jsonrpc", "2.0", "id", id, "method", method, "params", params))
	if timeout > 0 {
		time.AfterFunc(timeout, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if w := s.pending[id]; w != nil {
				delete(s.pending, id)
				w(nil, errors.New(method+" timed out"))
			}
		})
	}
}

func (s *Session) notify(method string, params any) {
	s.send(obj("jsonrpc", "2.0", "method", method, "params", params))
}

func (s *Session) send(message ordered) {
	stdin := s.stdin
	if stdin == nil || s.finished {
		return
	}
	line, err := message.MarshalJSON()
	if err != nil {
		return
	}
	line = append(line, '\n')
	// Written in order, off the lock: an agent that isn't reading mustn't hold up the office.
	s.writes.push(func() { _, _ = stdin.Write(line) })
}

func (s *Session) fail(message string) {
	s.output(notice("bad", message))
	cmd := s.cmd
	s.finish(-1, message)
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (s *Session) finish(code int, msg string) {
	if s.finished {
		return
	}
	s.finished = true
	quiet := s.closing
	waiters := s.pending
	s.pending = map[int]func(any, error){}
	s.cmd = nil
	if s.stdin != nil {
		stdin := s.stdin
		s.writes.push(func() { _ = stdin.Close() })
		s.stdin = nil
	}
	s.emit(func(e Events) { e.Exit(code, msg, quiet) })
	// What was waiting on an answer hears it never comes, after the exit, as the Node office's
	// promises do.
	for _, w := range waiters {
		w(nil, errors.New("the DeepSeek Harness process ended"))
	}
}

func (s *Session) output(text string) {
	s.emit(func(e Events) { e.Output(text) })
}

func (s *Session) emit(f func(Events)) {
	ev := s.events
	s.out.push(func() { f(ev) })
}

// ---------------------------------------------------------------------------------------------

// serial runs what it's given in order, on a goroutine of its own while there's anything to run.
type serial struct {
	mu      sync.Mutex
	queue   []func()
	running bool
}

func (q *serial) push(f func()) {
	q.mu.Lock()
	q.queue = append(q.queue, f)
	if q.running {
		q.mu.Unlock()
		return
	}
	q.running = true
	q.mu.Unlock()
	go func() {
		for {
			q.mu.Lock()
			if len(q.queue) == 0 {
				q.running = false
				q.mu.Unlock()
				return
			}
			f := q.queue[0]
			q.queue = q.queue[1:]
			q.mu.Unlock()
			f()
		}
	}()
}

// ordered is a JSON object with its keys in the order given, leaving out nil values as
// JSON.stringify leaves out undefined.
type ordered []any

func obj(kv ...any) ordered { return ordered(kv) }

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	for i := 0; i+1 < len(o); i += 2 {
		if o[i+1] == nil {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		k, _ := json.Marshal(o[i])
		b.Write(k)
		b.WriteByte(':')
		v, err := marshal(o[i+1])
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// MarshalJSON writes o back as it came.
func (o *Obj) MarshalJSON() ([]byte, error) {
	if o == nil {
		return []byte("null"), nil
	}
	kv := make(ordered, 0, 2*len(o.keys))
	for _, k := range o.keys {
		v := o.vals[k]
		if v == nil {
			v = json.RawMessage("null")
		}
		kv = append(kv, k, v)
	}
	return kv.MarshalJSON()
}
