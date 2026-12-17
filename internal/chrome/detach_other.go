//go:build !unix

package chrome

import "os/exec"

func detach(*exec.Cmd) {}
