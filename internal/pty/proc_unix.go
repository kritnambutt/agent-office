//go:build !windows

package pty

import (
	"io/fs"
	"os"
	"syscall"
)

func hangUp(p *os.Process) error {
	return p.Signal(syscall.SIGHUP)
}

func exeExts() []string { return []string{""} }

func executable(st fs.FileInfo) bool { return st.Mode()&0o111 != 0 }

// ownerOnly makes the files this process creates from now on its owner's alone.
func ownerOnly() { syscall.Umask(0o077) }

// detached starts a process in a session of its own, so it outlives the office and never sees
// its Ctrl+C.
func detached() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }
