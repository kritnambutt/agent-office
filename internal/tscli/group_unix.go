//go:build !windows

package tscli

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the command in a process group of its own, and cancelling kills the whole group.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
