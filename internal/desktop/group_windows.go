package desktop

import (
	"os/exec"
	"syscall"
)

func setGroup(*exec.Cmd) {}

// signalGroup on Windows can only kill, and only the office itself.
func signalGroup(cmd *exec.Cmd, _ syscall.Signal) { _ = cmd.Process.Kill() }

// interrupt can't send Ctrl+C to another console process: the office is killed.
func interrupt(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

// terminate on Windows can only kill the office.
func terminate(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
