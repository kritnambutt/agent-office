package tscli

import "os/exec"

// ownGroup on Windows leaves the default: cancelling kills the command itself.
func ownGroup(*exec.Cmd) {}
