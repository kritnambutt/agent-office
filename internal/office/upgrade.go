package office

// Upgrading the office from its UI (src/server/ws/handlers/settings.ts): internal/upgrade builds the
// newest version beside this one and swaps it in, then the office restarts into it.

import (
	"os"
	"syscall"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/upgrade"
)

func init() {
	handle(map[string]handler{
		"upgrade.check": func(o *Office, _ *Client, _ Msg) { go o.upgrader.Check() },
		"upgrade.start": upgradeStart,
	})
}

// openUpgrader is the upgrader of the checkout the office was built in. Only deploy/provision.sh's
// systemd unit turns it on (AGENT_OFFICE_SELF_UPDATE=1), and it restarts the office whenever it exits.
func (o *Office) openUpgrader() *upgrade.Upgrader {
	dir := ""
	if exe, err := os.Executable(); err == nil {
		dir = upgrade.FindAppDir(exe)
	}
	return upgrade.New(dir, os.Getenv("AGENT_OFFICE_SELF_UPDATE") == "1", func(s protocol.UpgradeState) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.broadcast(protocol.UpgradeMsg{T: "upgrade", State: s}, "", false)
	}, func() {
		// As a plain kill would: workers keep running for the new version to pick back up.
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	})
}

func upgradeStart(o *Office, c *Client, _ Msg) {
	who := c.peer.Name
	// It looks upstream first, which takes a moment: not with the office locked.
	go func() {
		err := o.upgrader.Start(who)
		o.mu.Lock()
		defer o.mu.Unlock()
		if err != "" {
			o.warn(c, err)
		} else {
			o.toastAll(who+" is upgrading the office — it restarts when the new version is built", "info")
		}
	}()
}
