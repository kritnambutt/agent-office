//go:build unix

package chrome

import (
	"os/exec"
	"syscall"
)

// detach starts the browser in a session of its own, so it outlives the worker's tool that started it.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
