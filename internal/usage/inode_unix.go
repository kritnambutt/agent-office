//go:build !windows

package usage

import (
	"fmt"
	"os"
	"syscall"
)

// inode is the file's device and inode, so a file swapped in at the same path reads afresh.
func inode(st os.FileInfo) string {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", s.Dev, s.Ino)
	}
	return ""
}

// openFlags: a rollout is read as the file it is, never through a link, and never waits on a pipe.
const openFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
