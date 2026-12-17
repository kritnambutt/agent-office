package tunnel

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

// The SSH half of `agent-office tunnel office@<address>`: localhost:<port> here to the office's
// port on its machine, the one thing an invited key may forward to. Everything else the client
// does goes through that one forward. A tunnel that drops (the laptop slept, the Wi-Fi changed)
// is opened again.

const (
	lookEvery  = 300 * time.Millisecond
	retryFirst = 2 * time.Second
	retryMax   = 30 * time.Second
)

// SSHArgs is the ssh arguments that forward localhost:<localPort> to the office's port on its machine.
func SSHArgs(target string, localPort, officePort int, extra []string) []string {
	args := []string{
		"-N",
		"-o", "ExitOnForwardFailure=yes",
		// Notices within a minute that the other end is gone, so the tunnel can be opened again.
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-L", fmt.Sprintf("%d:localhost:%d", localPort, officePort),
	}
	return append(append(args, extra...), target)
}

// SSH keeps one ssh running.
type SSH struct {
	args    []string
	office  *Office
	dropped func()
	back    func()

	mu      sync.Mutex
	cmd     *exec.Cmd
	exited  chan struct{}
	stopped bool
}

// Open opens the tunnel and keeps it open: why it couldn't be opened, or "" once the office answers
// through it. ssh asks for a passphrase, or whether to trust the server, in the terminal.
func (s *SSH) Open() string {
	err := s.once()
	if err == "" {
		go s.keep()
	}
	return err
}

// Stop closes it.
func (s *SSH) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	if s.cmd != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
}

func (s *SSH) isStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

// once runs one ssh: "" once the office answers through it, or why it never did.
func (s *SSH) once() string {
	cmd := exec.Command("ssh", s.args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "ssh isn't installed on this computer"
		}
		return "couldn't run ssh: " + err.Error()
	}
	exited := make(chan struct{})
	var code int
	go func() {
		cmd.Wait()
		code = cmd.ProcessState.ExitCode()
		close(exited)
	}()
	s.mu.Lock()
	s.cmd, s.exited = cmd, exited
	s.mu.Unlock()
	for {
		select {
		case <-exited:
			if code > 0 {
				return fmt.Sprintf("ssh couldn't open the tunnel (it exited with %d)", code)
			}
			return "ssh couldn't open the tunnel"
		default:
		}
		if s.office.Up() {
			return ""
		}
		select {
		case <-exited:
		case <-time.After(lookEvery):
		}
	}
}

// keep waits for the tunnel to drop, then opens it again, for as long as it takes.
func (s *SSH) keep() {
	for wait := retryFirst; !s.isStopped(); {
		s.mu.Lock()
		exited := s.exited
		s.mu.Unlock()
		<-exited
		if s.isStopped() {
			return
		}
		s.dropped()
		for {
			time.Sleep(wait)
			if s.isStopped() {
				return
			}
			if s.once() == "" {
				break
			}
			wait = min(wait*2, retryMax)
		}
		if s.isStopped() {
			return
		}
		wait = retryFirst
		s.back()
	}
}
