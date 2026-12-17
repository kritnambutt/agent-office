package squeeze

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/kritnambutt/agent-office/internal/savings"
)

// IO is where Main reads and writes; the zero value is the process's own.
type IO struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	// Terminal: stdout is a person's screen, so nothing is cut.
	Terminal func() bool
}

const (
	// MaxCapture is as much output as is held to filter: past it, the rest goes straight through.
	MaxCapture = 32 << 20
	// Keep is how many full outputs are kept for --full, and KeepBytes how much of them in all.
	Keep      = 100
	KeepBytes = 64 << 20
)

var idPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// Main is `agent-office squeeze`:
//
//	squeeze [--store dir] [--] command args…   run it, its output cut down by the filter for it
//	squeeze [--store dir] --full id             what was cut from one, all of it
//	squeeze --shim dir -- command args…         the same, from one of the scripts WriteShims writes
//
// The store is AGENT_OFFICE_SQUEEZE_STORE when --store doesn't say. What a filter cut is added to
// the savings log AGENT_OFFICE_SAVINGS names (internal/savings), when it names one.
// The command's exit code is squeeze's. With no filter for the command, with stdout on a person's
// screen, or with AGENT_OFFICE_SQUEEZE=off, the output goes through as it is; if a filter fails,
// the whole output does.
func Main(args []string, o IO) int {
	o = o.defaults()
	store, full, shim := o.Getenv("AGENT_OFFICE_SQUEEZE_STORE"), "", ""
	for len(args) > 0 {
		switch {
		case args[0] == "--":
			args = args[1:]
		case args[0] == "--store" && len(args) > 1:
			store, args = args[1], args[2:]
			continue
		case args[0] == "--shim" && len(args) > 1:
			shim, args = args[1], args[2:]
			continue
		case args[0] == "--full" && len(args) > 1:
			full, args = args[1], args[2:]
			continue
		}
		break
	}
	if full != "" {
		return o.full(store, full)
	}
	if len(args) == 0 {
		fmt.Fprintln(o.Stderr, "usage: squeeze command [args…]   |   squeeze --full id")
		return 2
	}
	var env []string
	for len(args) > 1 && envVar.MatchString(args[0]+" ") {
		env, args = append(env, args[0]), args[1:]
	}
	// Run by a shim: the command is the real one, found on PATH past the shims, and so is everything
	// it runs in turn; one asked for a format a program reads is left as it is.
	childEnv := os.Environ()
	if shim != "" {
		path := withoutDir(os.Getenv("PATH"), shim)
		childEnv = append(childEnv, "PATH="+path)
		if real := lookPath(args[0], path); real != "" {
			args[0] = real
		}
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(childEnv, env...)
	cmd.Stdin = o.Stdin

	var f *Filter
	line := strings.Join(append([]string{filepath.Base(args[0])}, args[1:]...), " ")
	if o.Getenv("AGENT_OFFICE_SQUEEZE") != "off" && !o.Terminal() && (shim == "" || !asked.MatchString(line)) {
		if filters, err := Filters(); err == nil {
			f = Find(filters, line)
		}
	}
	if f == nil {
		cmd.Stdout, cmd.Stderr = o.Stdout, o.Stderr
		return wait(cmd, o.Stderr)
	}
	held := &capture{out: o.Stdout, max: MaxCapture}
	cmd.Stdout, cmd.Stderr = held, o.Stderr
	if f.Stderr {
		cmd.Stderr = held
	}
	code := wait(cmd, o.Stderr)
	if held.spilled {
		return code
	}
	raw := held.buf.String()
	out, lost := apply(f, raw)
	if lost && store != "" {
		if id, err := keep(store, raw); err == nil {
			out += fmt.Sprintf("\n[squeeze: cut from %d lines; all of it: squeeze --full %s]", strings.Count(raw, "\n"), id)
		}
	}
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	_, _ = io.WriteString(o.Stdout, out)
	if log := o.Getenv("AGENT_OFFICE_SAVINGS"); log != "" {
		_ = savings.Append(log, savings.Entry{Worker: o.Getenv("AGENT_OFFICE_WORKER_ID"), By: savings.Squeeze, What: savings.Head(line), Raw: len(raw), Kept: len(out)})
	}
	return code
}

func (o IO) defaults() IO {
	if o.Stdin == nil {
		o.Stdin = os.Stdin
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Terminal == nil {
		o.Terminal = func() bool {
			st, err := os.Stdout.Stat()
			return err == nil && st.Mode()&os.ModeCharDevice != 0
		}
	}
	return o
}

// apply is f.Apply, or the output as it is if the filter fails.
func apply(f *Filter, raw string) (out string, lost bool) {
	defer func() {
		if recover() != nil {
			out, lost = raw, false
		}
	}()
	return f.Apply(raw)
}

// wait runs cmd to its end, passing on Ctrl-C and SIGTERM, and is its exit code as a shell has it.
func wait(cmd *exec.Cmd, stderr io.Writer) int {
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "squeeze: %s: %v\n", cmd.Args[0], err)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return 127
		}
		return 126
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				_ = cmd.Process.Signal(s)
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	signal.Stop(sigs)
	close(done)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return exit.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

// capture holds output up to max; past that it writes what it held and all the rest straight out.
type capture struct {
	buf     bytes.Buffer
	out     io.Writer
	max     int
	spilled bool
}

func (c *capture) Write(p []byte) (int, error) {
	if c.spilled {
		return c.out.Write(p)
	}
	if c.buf.Len()+len(p) <= c.max {
		return c.buf.Write(p)
	}
	c.spilled = true
	if _, err := c.out.Write(c.buf.Bytes()); err != nil {
		return 0, err
	}
	c.buf = bytes.Buffer{}
	return c.out.Write(p)
}

// keep saves a command's whole output in store for --full, and drops the oldest past Keep files
// or KeepBytes.
func keep(store, raw string) (string, error) {
	if err := os.MkdirAll(store, 0o700); err != nil {
		return "", err
	}
	var b [3]byte
	_, _ = rand.Read(b[:])
	id := fmt.Sprintf("%s-%x", time.Now().Format("20060102-150405"), b)
	if err := os.WriteFile(filepath.Join(store, id+".txt"), []byte(raw), 0o600); err != nil {
		return "", err
	}
	entries, _ := os.ReadDir(store)
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(b.Name(), a.Name()) })
	total, n := 0, 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".txt") || !idPattern.MatchString(strings.TrimSuffix(e.Name(), ".txt")) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		n++
		total += int(info.Size())
		if n > Keep || (n > 1 && total > KeepBytes) {
			_ = os.Remove(filepath.Join(store, e.Name()))
		}
	}
	return id, nil
}

func (o IO) full(store, id string) int {
	if store == "" || !idPattern.MatchString(id) {
		fmt.Fprintf(o.Stderr, "squeeze: no output %q\n", id)
		return 1
	}
	b, err := os.ReadFile(filepath.Join(store, id+".txt"))
	if err != nil {
		fmt.Fprintf(o.Stderr, "squeeze: output %s isn't kept any more\n", id)
		return 1
	}
	_, _ = o.Stdout.Write(b)
	return 0
}

// lookPath is where name is on path, or "" (a name with a slash is itself).
func lookPath(name, path string) string {
	if strings.ContainsRune(name, '/') {
		return name
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		file := filepath.Join(dir, name)
		if st, err := os.Stat(file); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return file
		}
	}
	return ""
}
