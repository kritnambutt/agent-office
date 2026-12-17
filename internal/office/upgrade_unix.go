//go:build !windows

package office

import (
	"os"
	"syscall"
)

// terminateSelf ends the office as a plain kill would, for its service manager to start the new one.
func terminateSelf() { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) }
