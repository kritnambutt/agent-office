package pty

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	gopty "github.com/aymanbagabas/go-pty"
)

// proc is a program running in a terminal of its own.
type proc struct {
	p        gopty.Pty
	cmd      *gopty.Cmd
	pid      int
	in       chan []byte
	closed   chan struct{}
	stopOnce sync.Once
}

// startProc runs o in a new terminal. onData gets its output as whole UTF-8 characters; onExit
// its exit code, once, after the last onData.
func startProc(o SpawnOpts, onData func(string), onExit func(code int)) (*proc, error) {
	p, err := gopty.New()
	if err != nil {
		return nil, err
	}
	if err := p.Resize(max(o.Cols, 1), max(o.Rows, 1)); err != nil {
		_ = p.Close()
		return nil, err
	}
	env := make([]string, 0, len(o.Env)+1)
	for k, v := range o.Env {
		if k != "TERM" {
			env = append(env, k+"="+v)
		}
	}
	env = append(env, "TERM=xterm-256color") // as node-pty sets it from the terminal's name
	file, err := lookPath(o.File, o.Env["PATH"], o.Cwd)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	cmd := p.Command(file, o.Args...)
	cmd.Args[0] = o.File
	cmd.Env = env
	cmd.Dir = o.Cwd
	if err := cmd.Start(); err != nil {
		_ = p.Close()
		return nil, err
	}
	pr := &proc{p: p, cmd: cmd, pid: cmd.Process.Pid, in: make(chan []byte, 256), closed: make(chan struct{})}
	// With the office's copy of the terminal's other end closed, reading ends once the program
	// and everything it started have let go of it.
	if u, ok := p.(gopty.UnixPty); ok {
		_ = u.Slave().Close()
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		buf := make([]byte, 64<<10)
		var carry []byte
		for {
			n, err := p.Read(buf)
			if n > 0 {
				b := append(carry, buf[:n]...)
				// Hold back a character cut in two by the read.
				cut := len(b)
				for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
					if utf8.RuneStart(b[i]) {
						if !utf8.FullRune(b[i:]) {
							cut = i
						}
						break
					}
				}
				if cut > 0 {
					onData(strings.ToValidUTF8(string(b[:cut]), "�"))
				}
				carry = append([]byte(nil), b[cut:]...)
			}
			if err != nil {
				if len(carry) > 0 {
					onData(strings.ToValidUTF8(string(carry), "�"))
				}
				return
			}
		}
	}()
	go func() {
		for {
			select {
			case b := <-pr.in:
				if _, err := p.Write(b); err != nil {
					return
				}
			case <-pr.closed:
				return
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		code := 0
		if st := cmd.ProcessState; st != nil && st.ExitCode() >= 0 {
			code = st.ExitCode() // killed by a signal: 0, as node-pty reports it
		}
		select {
		case <-read:
		case <-time.After(time.Second):
			// Something it started still holds the terminal: it goes with it.
		}
		pr.stop()
		<-read
		onExit(code)
	}()
	return pr, nil
}

func (pr *proc) stop() {
	pr.stopOnce.Do(func() {
		close(pr.closed)
		_ = pr.p.Close()
	})
}

// write types data into the terminal, in order, without waiting for the program to read it.
func (pr *proc) write(data string) {
	select {
	case pr.in <- []byte(data):
	case <-pr.closed:
	}
}

func (pr *proc) resize(cols, rows int) error {
	if cols < 1 || rows < 1 {
		return errors.New("bad size")
	}
	return pr.p.Resize(cols, rows)
}

// kill hangs up on the program, as node-pty's kill() does.
func (pr *proc) kill() {
	_ = hangUp(pr.cmd.Process)
}

// lookPath finds file the way the program's own environment would: on its PATH, relative to cwd.
func lookPath(file, path, cwd string) (string, error) {
	if strings.ContainsRune(file, filepath.Separator) || strings.ContainsRune(file, '/') {
		if !filepath.IsAbs(file) {
			file = filepath.Join(cwd, file)
		}
		return file, nil
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		for _, ext := range exeExts() {
			p := filepath.Join(dir, file+ext)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && executable(st) {
				return p, nil
			}
		}
	}
	return exec.LookPath(file)
}
