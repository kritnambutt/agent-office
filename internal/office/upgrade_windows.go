package office

import "os"

// terminateSelf ends the office for its service manager to start the new one. Windows has no
// SIGTERM to send oneself, so it exits; the self-upgrade only runs under deploy/provision.sh's
// systemd unit anyway.
func terminateSelf() { os.Exit(0) }
