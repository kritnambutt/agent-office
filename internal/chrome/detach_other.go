//go:build !unix

package chrome

import "os/exec"

func detach(*exec.Cmd) {}

// alive can't tell elsewhere; the caller's wait for the profile's lock does.
func alive(int) bool { return false }
