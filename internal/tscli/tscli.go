// Package tscli finds and runs Tailscale's command for the office's phone switch (internal/phone)
// and public artifact links (internal/artifacts).
//
// On a Mac, `tailscale` on PATH is often a two-line shell script that runs the app's own binary.
// Killing the script on a timeout left that binary running, holding the output pipe open, and Go
// waited on the pipe for good: the Pair a phone window sat on "Working…" while `tailscale serve`
// waited for someone to turn Serve on. So the app's binary is used straight when it's there, the
// command runs in a process group of its own that a timeout kills whole, and Wait never waits on
// a pipe for more than a second after that.
package tscli

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// macApp is the Tailscale app's own command (the standalone and App Store builds alike).
const macApp = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"

// others are where the command is when it isn't on PATH: Homebrew's, and a plain install's.
var others = []string{"/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale", "/usr/bin/tailscale"}

// Find is Tailscale's command: AGENT_OFFICE_TAILSCALE_CLI if set, the Mac app's own binary, then
// `tailscale` on PATH, then the usual places. "" when there's none.
func Find() string {
	if p := os.Getenv("AGENT_OFFICE_TAILSCALE_CLI"); p != "" {
		return p
	}
	if runtime.GOOS == "darwin" && isFile(macApp) {
		return macApp
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	for _, p := range others {
		if isFile(p) {
			return p
		}
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Command is bin with args, run as the command line (never as the Mac app), ended whole when ctx is: it and anything it started are killed, and
// Wait gives up on their output a second after.
func Command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	// The Mac app's binary picks CLI or app from its environment: with no TERM (an office the
	// desktop app started), it tries to open a second app window, prints "The Tailscale GUI failed
	// to start", and answers nothing. TAILSCALE_BE_CLI says which one we want.
	cmd.Env = append(os.Environ(), "TAILSCALE_BE_CLI=1")
	ownGroup(cmd)
	cmd.WaitDelay = time.Second
	return cmd
}
