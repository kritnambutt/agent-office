//go:build windows

package pty

import (
	"io/fs"
	"os"
	"strings"
	"syscall"
)

func hangUp(p *os.Process) error {
	return p.Kill()
}

func exeExts() []string {
	exts := []string{""}
	for _, e := range strings.Split(os.Getenv("PATHEXT"), ";") {
		if e != "" {
			exts = append(exts, strings.ToLower(e))
		}
	}
	return exts
}

func executable(fs.FileInfo) bool { return true }

func ownerOnly() {}

func detached() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
}
