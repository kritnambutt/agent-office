// Package desktop runs the office for the desktop app (desktop/): the agent-office binary as a
// child process, with the environment a login shell gives (an app opened from the Dock gets
// almost none, so no Homebrew on PATH and no agent CLIs), started again when it dies, and stopped
// with the app. The app opens whatever URL the office says it's ready on.
//
// It has no Wails in it, so it builds and is tested with the rest of the office; desktop/ is the
// small Wails program around it.
package desktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Env is set to 1 in the office's environment; it then prints ReadyPrefix and the URL to open.
const Env = "AGENT_OFFICE_DESKTOP"

// ReadyPrefix starts the line the office prints once it's listening.
const ReadyPrefix = "agent-office desktop ready: "

// Options are how to run the office.
type Options struct {
	// Binary is the agent-office executable.
	Binary string
	// Args go after the ones the app always passes (--host 127.0.0.1 --port <free> --no-open).
	Args []string
	// Env is the office's environment; nil is LoginEnv().
	Env []string
	// Ready gets the URL to open each time the office (re)starts.
	Ready func(url string)
	// Down hears why the office stopped when it wasn't asked to, before it's started again.
	Down func(why string)
	// Log gets the office's output; nil is the app's own log.
	Log io.Writer
}

// Office is the running office.
type Office struct {
	o      Options
	mu     sync.Mutex
	cmd    *exec.Cmd
	stop   context.CancelFunc
	done   chan struct{}
	waited chan struct{}
}

// Start runs the office, and keeps it running until Stop: a crash starts it again after a pause
// that grows each time it dies quickly (1s up to 30s), and resets once it has run a minute.
func Start(o Options) (*Office, error) {
	if o.Binary == "" {
		return nil, errors.New("no agent-office binary")
	}
	if o.Env == nil {
		o.Env = LoginEnv()
	}
	if o.Log == nil {
		o.Log = log.Writer()
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &Office{o: o, stop: cancel, done: make(chan struct{})}
	go d.keep(ctx)
	return d, nil
}

func (d *Office) keep(ctx context.Context) {
	defer close(d.done)
	pause := time.Second
	for {
		started := time.Now()
		err := d.run(ctx)
		if ctx.Err() != nil {
			return
		}
		why := "the office stopped"
		if err != nil {
			why = fmt.Sprintf("the office stopped: %v", err)
		}
		if d.o.Down != nil {
			d.o.Down(why)
		}
		if time.Since(started) > time.Minute {
			pause = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, 30*time.Second)
	}
}

// run starts the office once and waits for it to end.
func (d *Office) run(ctx context.Context) error {
	port, err := freePort()
	if err != nil {
		return err
	}
	args := append([]string{"--host", "127.0.0.1", "--port", strconv.Itoa(port), "--no-open"}, d.o.Args...)
	cmd := exec.Command(d.o.Binary, args...)
	cmd.Env = append(withoutKey(d.o.Env, Env), Env+"=1")
	cmd.Stderr = d.o.Log
	setGroup(cmd)
	// A pipe of our own rather than StdoutPipe: something the office started that kept its stdout
	// (the terminal host) mustn't keep Wait from seeing the office exit.
	out, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer out.Close()
	cmd.Stdout = w
	d.mu.Lock()
	if ctx.Err() != nil {
		d.mu.Unlock()
		w.Close()
		return nil
	}
	err = cmd.Start()
	w.Close()
	if err != nil {
		d.mu.Unlock()
		return err
	}
	d.cmd = cmd
	d.waited = make(chan struct{})
	waited := d.waited
	d.mu.Unlock()

	go func() {
		lines := bufio.NewScanner(out)
		lines.Buffer(make([]byte, 64<<10), 1<<20)
		for lines.Scan() {
			line := lines.Text()
			if url, ok := strings.CutPrefix(line, ReadyPrefix); ok {
				if d.o.Ready != nil {
					d.o.Ready(strings.TrimSpace(url))
				}
				continue
			}
			fmt.Fprintln(d.o.Log, line)
		}
	}()
	err = cmd.Wait()
	close(waited)
	return err
}

// Stop ends the office for good, as Ctrl+C in its terminal would: its workers stop too (a plain
// SIGTERM would leave them running for the next office to take back). Past `grace` it's killed,
// with whatever it started. It doesn't start again.
func (d *Office) Stop(grace time.Duration) { d.end(interrupt, grace) }

// Handover ends the office for a newer one to take over, as a plain kill would: its workers keep
// running in their terminal host, and the next office picks them back up. The app does this when
// it quits to restart into an update. Past `grace` it's killed, with whatever it started.
func (d *Office) Handover(grace time.Duration) { d.end(terminate, grace) }

func (d *Office) end(signal func(*exec.Cmd), grace time.Duration) {
	d.stop()
	d.mu.Lock()
	cmd, waited := d.cmd, d.waited
	d.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		signal(cmd)
		select {
		case <-waited:
		case <-time.After(grace):
			signalGroup(cmd, syscall.SIGKILL)
		}
	}
	<-d.done
}

// PreferredPort is the port the office takes when it's free, so the Agent Office open in the
// browser (and a bookmark of it) is at the same address every time the app starts it.
const PreferredPort = 4319

// freePort is PreferredPort when nothing has it, else any free port.
func freePort() (int, error) {
	if l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(PreferredPort)); err == nil {
		l.Close()
		return PreferredPort, nil
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func withoutKey(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// LoginEnv is the environment a login shell of the user's sets up (their PATH with Homebrew, nvm,
// the agent CLIs), over this process's own. Where there's no such shell, or it takes over 10s or
// fails, it's this process's own.
func LoginEnv() []string {
	shell := os.Getenv("SHELL")
	if runtime.GOOS == "windows" {
		return os.Environ()
	}
	if shell == "" {
		shell = "/bin/zsh"
		if runtime.GOOS != "darwin" {
			shell = "/bin/sh"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// -i too, as zsh and bash only read .zshrc / .bashrc (where PATH is often set) for one.
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", "env -0")
	cmd.Stdin = nil
	cmd.Stderr = io.Discard
	setGroup(cmd) // no terminal of its own to take over
	out, err := cmd.Output()
	if err != nil {
		return os.Environ()
	}
	return mergeEnv(os.Environ(), parseEnv(out))
}

// parseEnv reads `env -0`.
func parseEnv(b []byte) []string {
	var out []string
	for _, kv := range bytes.Split(b, []byte{0}) {
		if s := string(kv); strings.Contains(s, "=") && !strings.HasPrefix(s, "=") {
			out = append(out, s)
		}
	}
	return out
}

// mergeEnv is base with over's values in place of its own, and over's new ones added.
func mergeEnv(base, over []string) []string {
	keys := map[string]int{}
	out := []string{}
	for _, list := range [][]string{base, over} {
		for _, kv := range list {
			k := kv[:strings.IndexByte(kv, '=')]
			if k == "SHLVL" || k == "_" || k == "PWD" || k == "OLDPWD" {
				continue
			}
			if i, ok := keys[k]; ok {
				out[i] = kv
				continue
			}
			keys[k] = len(out)
			out = append(out, kv)
		}
	}
	return out
}

// Binary finds agent-office for the app: Beside it, else on PATH in env.
func Binary(env []string) string {
	if p := Beside(); p != "" {
		return p
	}
	return OnPath(env)
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "agent-office.exe"
	}
	return "agent-office"
}

// Beside is the agent-office beside the app's own executable (in a .app, in Contents/MacOS or
// Contents/Resources), or "".
func Beside() string {
	name := exeName()
	if self, err := os.Executable(); err == nil {
		dir := filepath.Dir(self)
		for _, p := range []string{filepath.Join(dir, name), filepath.Join(dir, "..", "Resources", name)} {
			if info, err := os.Stat(p); err == nil && !info.IsDir() && p != self {
				return p
			}
		}
	}
	return ""
}

// OnPath is the agent-office on PATH in env, or "".
func OnPath(env []string) string {
	name := exeName()
	for _, kv := range env {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, dir := range filepath.SplitList(path) {
				p := filepath.Join(dir, name)
				if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
					return p
				}
			}
		}
	}
	return ""
}
