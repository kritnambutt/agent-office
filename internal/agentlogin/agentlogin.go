// Package agentlogin is Settings › Sign-ins: signing this computer's agent CLIs in from the app, one
// provider at a time.
//
// Each provider's own CLI does the signing in, as it would in a terminal: `claude auth login`,
// `codex login`, `agy login`, `cursor-agent login`. The CLI opens the provider's sign-in page in
// the computer's browser, the page hands the result back to the CLI (on a localhost callback, or a
// code the person pastes), and the CLI keeps it where it always does. The office only starts the
// CLI in a terminal of its own, passes the link on (for when the browser didn't open) and types in
// a pasted code. It never reads, keeps or forwards a token: sign-in completes in the provider's
// own flow, into its own unmodified CLI, which is what the providers' terms ask of other apps.
//
// It's for the office's own sign-ins, which every worker started without an account of its own
// runs on. Accounts that sign in on their own (internal/signins) are a different thing.
package agentlogin

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/kritnambutt/hive-deck/internal/pty"
)

// Spec is how one provider's CLI signs in and out.
type Spec struct {
	Login, Logout []string
}

// Specs are the providers whose CLI signs in through the browser by itself. The rest (OpenCode
// asks which of many services, Gemini signs in from inside its own session) stay a terminal job.
var Specs = map[string]Spec{
	"claude":      {Login: []string{"auth", "login", "--claudeai"}, Logout: []string{"auth", "logout"}},
	"codex":       {Login: []string{"login"}, Logout: []string{"logout"}},
	"antigravity": {Login: []string{"login"}, Logout: []string{"logout"}},
	"cursor":      {Login: []string{"login"}, Logout: []string{"logout"}},
}

// OneClick says whether provider signs in from Settings › Sign-ins.
func OneClick(provider string) bool {
	_, ok := Specs[provider]
	return ok
}

// The states a sign-in goes through.
const (
	Running = "running"
	Done    = "done"
	Failed  = "failed"
)

// Flow is one provider's sign-in, under way or just over.
type Flow struct {
	Provider string `json:"provider"`
	State    string `json:"state"`
	// URL is the sign-in page, once the CLI has printed it: for when the browser didn't open.
	URL string `json:"url,omitempty"`
	// Sent is true once a pasted code went in, while the CLI checks it.
	Sent  bool   `json:"sent,omitempty"`
	Error string `json:"error,omitempty"`
	// At is when it started.
	At int64 `json:"at"`
}

// Proc is a CLI running in a terminal.
type Proc interface {
	Write(data string)
	Kill()
}

// Options are what a Manager needs from the office.
type Options struct {
	// Command is the CLI that runs provider ("" when there's none).
	Command func(provider string) string
	// Dir is where the CLIs run.
	Dir string
	// Env is the environment they run with: nil for the office's own.
	Env func() map[string]string
	// Changed is told when provider's sign-in has changed (signed in, out, or gave up), so whatever
	// remembers who's signed in asks again.
	Changed func(provider string)
	// Spawn starts a CLI in a terminal: nil for the real thing.
	Spawn func(o pty.SpawnOpts, onData func(string), onExit func(code int)) (Proc, error)
	// Run runs a CLI to its end and says how it exited and the last thing it said: nil for the real thing.
	Run func(file string, args []string, dir string, env map[string]string) (int, string)
}

// FlowTime is how long a sign-in may wait on the person before it's stopped.
var FlowTime = 10 * time.Minute

// Manager runs the sign-ins, at most one per provider.
type Manager struct {
	o     Options
	mu    sync.Mutex
	flows map[string]*flow
}

type flow struct {
	Flow
	proc  Proc
	out   string
	sent  int // where the output after the last pasted code starts, or -1
	timer *time.Timer
}

func New(o Options) *Manager {
	if o.Env == nil {
		o.Env = environ
	}
	if o.Changed == nil {
		o.Changed = func(string) {}
	}
	if o.Spawn == nil {
		o.Spawn = func(so pty.SpawnOpts, onData func(string), onExit func(int)) (Proc, error) {
			p, err := pty.Run(so, onData, onExit)
			if err != nil {
				return nil, err
			}
			return p, nil
		}
	}
	if o.Run == nil {
		o.Run = run
	}
	return &Manager{o: o, flows: map[string]*flow{}}
}

// List is every sign-in under way or just over, in provider order.
func (m *Manager) List() []Flow {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Flow{}
	for _, f := range m.flows {
		out = append(out, f.Flow)
	}
	slices.SortFunc(out, func(a, b Flow) int { return strings.Compare(a.Provider, b.Provider) })
	return out
}

// Start starts signing provider in. It returns why it can't, or "".
func (m *Manager) Start(provider string) string {
	spec, ok := Specs[provider]
	if !ok {
		return "This agent signs in from its own terminal"
	}
	command := m.o.Command(provider)
	file := ""
	if command != "" {
		file, _ = exec.LookPath(command)
	}
	if file == "" {
		return "Its CLI isn't installed on this computer"
	}
	m.mu.Lock()
	m.stop(provider)
	f := &flow{Flow: Flow{Provider: provider, State: Running, At: time.Now().UnixMilli()}, sent: -1}
	m.flows[provider] = f
	env := m.o.Env()
	env["TERM"] = "xterm-256color"
	// Wide, so the link comes out on one line.
	p, err := m.o.Spawn(pty.SpawnOpts{File: file, Args: spec.Login, Cwd: m.o.Dir, Env: env, Cols: 4000, Rows: 40},
		func(d string) { m.data(f, d) },
		func(code int) { go m.exit(f, code) })
	if err != nil {
		delete(m.flows, provider)
		m.mu.Unlock()
		return "Couldn't start its sign-in: " + err.Error()
	}
	f.proc = p
	f.timer = time.AfterFunc(FlowTime, p.Kill)
	m.mu.Unlock()
	return ""
}

var (
	link      = regexp.MustCompile(`https://[^\s"'<>]+`)
	complaint = regexp.MustCompile(`(?i)invalid|error|failed|expired|try again`)
	codeChars = regexp.MustCompile(`^[\x21-\x7e]+$`)
)

func (m *Manager) data(f *flow, d string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f.out = tail(f.out+d, 50_000)
	text := plain(f.out)
	if f.URL == "" {
		if u := link.FindString(text); u != "" {
			f.URL = strings.TrimRight(u, ".,)")
		}
	}
	if f.sent >= 0 && f.sent <= len(f.out) && complaint.MatchString(plain(f.out[f.sent:])) {
		// Still running after complaining: the code didn't take, and it waits for another.
		f.Error = lastWords(f.out[f.sent:])
		if f.Error == "" {
			f.Error = "That code didn't work: copy it again, or start over"
		}
		f.sent, f.Sent = -1, false
	}
}

func (m *Manager) exit(f *flow, code int) {
	m.mu.Lock()
	if f.timer != nil {
		f.timer.Stop()
	}
	if m.flows[f.Provider] != f {
		m.mu.Unlock()
		return
	}
	f.proc = nil
	if code == 0 {
		f.State, f.Error, f.Sent = Done, "", false
	} else {
		f.State, f.Sent = Failed, false
		if f.Error = lastWords(f.out); f.Error == "" {
			f.Error = "Signing in stopped before it finished"
		}
	}
	m.mu.Unlock()
	m.o.Changed(f.Provider)
}

// Code types in the code the provider's sign-in page showed, where the CLI waits for one.
func (m *Manager) Code(provider, code string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.flows[provider]
	if f == nil || f.proc == nil {
		return "Start signing in first"
	}
	clean := strings.TrimSpace(code)
	if n := len(utf16.Encode([]rune(clean))); n < 4 || n > 2048 || !codeChars.MatchString(clean) {
		return "That doesn't look like the code from the sign-in page"
	}
	f.sent, f.Sent, f.Error = len(f.out), true, ""
	f.proc.Write(clean + "\r")
	return ""
}

// Cancel stops provider's sign-in, and forgets it.
func (m *Manager) Cancel(provider string) {
	m.mu.Lock()
	m.stop(provider)
	m.mu.Unlock()
}

// SignOut signs provider's CLI out. It returns why it didn't, or "".
func (m *Manager) SignOut(provider string) string {
	spec, ok := Specs[provider]
	if !ok {
		return "This agent signs out from its own terminal"
	}
	command := m.o.Command(provider)
	file := ""
	if command != "" {
		file, _ = exec.LookPath(command)
	}
	if file == "" {
		return "Its CLI isn't installed on this computer"
	}
	m.Cancel(provider)
	code, said := m.o.Run(file, spec.Logout, m.o.Dir, m.o.Env())
	m.o.Changed(provider)
	if code != 0 {
		if said == "" {
			said = "it stopped with an error"
		}
		return "Couldn't sign out: " + said
	}
	return ""
}

// Close stops every sign-in under way, as the office closes.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for p := range m.flows {
		m.stop(p)
	}
}

// stop ends provider's sign-in, if one is running, and forgets it. Call with m.mu held.
func (m *Manager) stop(provider string) {
	f := m.flows[provider]
	if f == nil {
		return
	}
	delete(m.flows, provider)
	if f.timer != nil {
		f.timer.Stop()
	}
	if f.proc != nil {
		f.proc.Kill()
	}
}

func environ() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

func run(file string, args []string, dir string, env map[string]string) (int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Dir = dir
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, ""
	}
	if e, ok := err.(*exec.ExitError); ok {
		return e.ExitCode(), lastWords(string(out))
	}
	return -1, err.Error()
}

var (
	oscSeq = regexp.MustCompile("\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)")
	csiSeq = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	escSeq = regexp.MustCompile("\x1b[@-_]")
	crlf   = regexp.MustCompile("\r\n?")
	noise  = regexp.MustCompile(`(?i)https?://|paste|code here|opening|browser|press enter|^[>›]\s*$`)
)

// plain is a terminal's output without its escapes, one line to a "\n".
func plain(s string) string {
	s = oscSeq.ReplaceAllString(s, "")
	s = csiSeq.ReplaceAllString(s, "")
	s = escSeq.ReplaceAllString(s, "")
	return crlf.ReplaceAllString(s, "\n")
}

// lastWords is the last thing a CLI said, minus the link and the prompts, for an error line.
func lastWords(s string) string {
	last := ""
	for _, l := range strings.Split(plain(s), "\n") {
		if l = strings.TrimSpace(l); l != "" && !noise.MatchString(l) {
			last = l
		}
	}
	if r := []rune(last); len(r) > 300 {
		last = string(r[:300])
	}
	return last
}

// tail is the last n bytes of s, cut where a character starts.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for i := 0; i < len(s) && i < 4; i++ {
		if s[i]&0xC0 != 0x80 {
			return s[i:]
		}
	}
	return s
}
