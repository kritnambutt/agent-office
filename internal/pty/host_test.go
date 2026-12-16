//go:build !windows

package pty

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHelperHost is the host when a test starts one as its own process (Client.Exe).
func TestHelperHost(t *testing.T) {
	if os.Getenv("PTY_TEST_HOST") != "1" {
		t.Skip("run by the other tests")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	os.Exit(RunHost(args))
}

// A data directory short enough for a socket inside it.
func dataDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "pty")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func helperClient(t *testing.T, dir string) *Client {
	t.Setenv("PTY_TEST_HOST", "1")
	c := NewClient(dir, nil)
	c.Exe = []string{os.Args[0], "-test.run=^TestHelperHost$", "--"}
	return c
}

// output collects what a terminal writes.
type output struct {
	mu sync.Mutex
	b  strings.Builder
}

func (o *output) add(s string) {
	o.mu.Lock()
	o.b.WriteString(s)
	o.mu.Unlock()
}

func (o *output) waitFor(t *testing.T, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		o.mu.Lock()
		got := o.b.String()
		o.mu.Unlock()
		if strings.Contains(got, want) {
			return
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	t.Fatalf("no %q in %q", want, o.b.String())
}

func waitExit(t *testing.T, p Proc) Exit {
	t.Helper()
	ch := make(chan Exit, 1)
	p.OnExit(func(e Exit) { ch <- e })
	select {
	case e := <-ch:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("never exited")
		return Exit{}
	}
}

func shell(dir, script string) SpawnOpts {
	return SpawnOpts{File: "sh", Args: []string{"-c", script}, Cwd: dir, Env: map[string]string{"PATH": os.Getenv("PATH"), "HOME": dir}, Cols: 40, Rows: 10}
}

// The whole round: an office starts the host, starts a terminal in it, restarts, and the next
// office picks the terminal up with its screen, title and progress, and carries on typing in it.
func TestTerminalOutlivesTheOffice(t *testing.T) {
	dir := dataDir(t)
	c := helperClient(t, dir)
	if !c.Connect() || !c.Hosted() {
		t.Fatal("no host")
	}
	p, err := c.Spawn(shell(dir, `printf '\033]0;Claude\007ภาษาไทย ready\033]9;4;3\007\n'; read x; echo "got:$x"; exit 3`))
	if err != nil {
		t.Fatal(err)
	}
	var out output
	p.OnData(out.add)
	out.waitFor(t, "ready")
	if p.ID() == "" || p.Pid() == 0 {
		t.Fatalf("id %q pid %d", p.ID(), p.Pid())
	}
	c.Detach()

	next := helperClient(t, dir)
	if !next.Connect() {
		t.Fatal("the next office found no host")
	}
	if next.Attach("nonsense") != nil {
		t.Fatal("attached to a session that isn't there")
	}
	a := next.Attach(p.ID())
	if a == nil {
		t.Fatal("not attached")
	}
	if !strings.Contains(a.Snapshot, "ภาษาไทย ready") || a.Title != "Claude" || !a.Busy || a.Cols != 40 || a.Rows != 10 || a.Proc.Pid() != p.Pid() {
		t.Fatalf("adopted %+v", a)
	}
	var again output
	a.Proc.OnData(again.add)
	a.Proc.Resize(50, 12)
	a.Proc.Write("hello\r")
	again.waitFor(t, "got:hello")
	if e := waitExit(t, a.Proc); e.Code != 3 || e.Lost {
		t.Fatalf("exit %+v", e)
	}
	next.Stop()
}

func TestStopEndsTheHostAndItsTerminals(t *testing.T) {
	dir := dataDir(t)
	writeToken(t, dir, "secret")
	h, err := StartHost(filepath.Join(dir, "pty.sock"), filepath.Join(dir, "pty-host.json"))
	if err != nil || h == nil {
		t.Fatal(err)
	}
	c := NewClient(dir, nil)
	c.Exe = []string{"/nonexistent"}
	if !c.Connect() {
		t.Fatal("no host")
	}
	p, _ := c.Spawn(shell(dir, "echo up; sleep 60"))
	var out output
	p.OnData(out.add)
	out.waitFor(t, "up")
	c.Stop()
	done := make(chan int)
	go func() { done <- h.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the host didn't stop")
	}
}

func writeToken(t *testing.T, dir, token string) {
	b, _ := json.Marshal(map[string]string{"token": token})
	if err := os.WriteFile(filepath.Join(dir, "pty-host.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHostTurnsAwayAWrongToken(t *testing.T) {
	dir := dataDir(t)
	writeToken(t, dir, "secret")
	sock := filepath.Join(dir, "pty.sock")
	h, err := StartHost(sock, filepath.Join(dir, "pty-host.json"))
	if err != nil || h == nil {
		t.Fatal(err)
	}
	defer func() {
		h.mu.Lock()
		h.quit()
		h.mu.Unlock()
	}()
	if st, err := os.Stat(sock); err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("socket %v %v", st.Mode(), err)
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write(frame(Msg{T: "hello", Token: "guess"}))
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, err := conn.Read(make([]byte, 100)); err == nil {
		t.Fatalf("answered a wrong token with %d bytes", n)
	}
	// A second host on the same socket leaves the first be.
	if again, err := StartHost(sock, filepath.Join(dir, "pty-host.json")); again != nil || err != nil {
		t.Fatalf("second host: %v %v", again, err)
	}
}

// A dead host: its terminals are lost to the office, which carries on without one.
func TestLosingTheHost(t *testing.T) {
	dir := dataDir(t)
	writeToken(t, dir, "secret")
	h, err := StartHost(filepath.Join(dir, "pty.sock"), filepath.Join(dir, "pty-host.json"))
	if err != nil || h == nil {
		t.Fatal(err)
	}
	lost := make(chan struct{}, 1)
	c := NewClient(dir, func() { lost <- struct{}{} })
	c.Exe = []string{"/nonexistent"}
	if !c.Connect() {
		t.Fatal("no host")
	}
	p, _ := c.Spawn(shell(dir, "echo up; sleep 60"))
	var out output
	p.OnData(out.add)
	out.waitFor(t, "up")
	h.mu.Lock()
	h.office.c.Close()
	h.mu.Unlock()
	select {
	case <-lost:
	case <-time.After(5 * time.Second):
		t.Fatal("not told")
	}
	if e := waitExit(t, p); !e.Lost {
		t.Fatalf("exit %+v", e)
	}
	if c.Hosted() {
		t.Fatal("still hosted")
	}
	local, err := c.Spawn(shell(dir, "echo here; exit 2"))
	if err != nil || local.ID() != "" {
		t.Fatalf("local %v %v", local, err)
	}
	var lo output
	local.OnData(lo.add)
	lo.waitFor(t, "here")
	if e := waitExit(t, local); e.Code != 2 {
		t.Fatalf("local exit %+v", e)
	}
	h.mu.Lock()
	h.stopAll()
	h.mu.Unlock()
	h.Wait()
}

func TestSpawnThatCannotStart(t *testing.T) {
	dir := dataDir(t)
	writeToken(t, dir, "secret")
	h, err := StartHost(filepath.Join(dir, "pty.sock"), filepath.Join(dir, "pty-host.json"))
	if err != nil || h == nil {
		t.Fatal(err)
	}
	c := NewClient(dir, nil)
	c.Exe = []string{"/nonexistent"}
	c.Connect()
	p, _ := c.Spawn(SpawnOpts{File: "no-such-program-here", Cwd: dir, Env: map[string]string{"PATH": dir}, Cols: 10, Rows: 2})
	if e := waitExit(t, p); e.Code != -1 || e.Error == "" {
		t.Fatalf("exit %+v", e)
	}
	c.Stop()
	h.Wait()
}

// A character the program wrote across two reads still arrives whole.
func TestSplitCharactersArriveWhole(t *testing.T) {
	dir := dataDir(t)
	var out output
	done := make(chan int, 1)
	// ก is e0 b8 81: written as two pieces with a pause between.
	_, err := startProc(shell(dir, `printf '\340\270'; sleep 0.3; printf '\201 ok'`), out.add, func(code int) { done <- code })
	if err != nil {
		t.Fatal(err)
	}
	out.waitFor(t, "ok")
	<-done
	out.mu.Lock()
	defer out.mu.Unlock()
	if !strings.Contains(out.b.String(), "ก ok") {
		t.Fatalf("%q", out.b.String())
	}
}
