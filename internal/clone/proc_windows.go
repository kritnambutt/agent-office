//go:build windows

package clone

import (
	"os"
	"os/exec"
)

// groups: Windows has no process groups to signal, so a clone doesn't outlive the office.
const groups = false

type sysSignal = int

const (
	sigTerm = 15
	sigKill = 9
)

func detach(*exec.Cmd) {}

func signalGroup(pid int, _ sysSignal) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func alive(int) bool { return false }
