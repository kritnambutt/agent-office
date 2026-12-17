//go:build !windows

package clone

import (
	"errors"
	"os/exec"
	"syscall"
)

// groups: signals go to the whole clone (gh, git, ssh, index-pack) as a process group.
const groups = true

type sysSignal = syscall.Signal

const (
	sigTerm = syscall.SIGTERM
	sigKill = syscall.SIGKILL
)

// detach runs the clone in a session of its own, with no terminal to ask on.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func signalGroup(pid int, sig sysSignal) { _ = syscall.Kill(-pid, sig) }

// alive says whether the process is still there.
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
