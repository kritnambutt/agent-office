// Package tailnet serves workers' web servers on the office's Tailscale network
// (src/server/tailnet.ts). On an office set up with `deploy/provision.sh --tailscale`, Tailscale
// Serve puts the office on https://<office>.ts.net for everyone on the tailnet. Each worker's web
// server gets its own port there too, https://<office>.ts.net:5173, which Serve also points at the
// office's port: the office checks the visitor is signed in and relays it by that port, like a
// service tunnel. Changing Tailscale's settings takes root, so this goes through a helper
// provision.sh installs (with a sudoers line) that only ever points a port at the office.
package tailnet

import (
	"bytes"
	"context"
	"log"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// firstSync is long enough for the first scan of workers' servers to land, so a restart doesn't
// drop them for a moment.
const firstSync = 10 * time.Second

// Tailnet points Serve at the office for exactly the workers' ports.
type Tailnet struct {
	host, helper string

	mu      sync.Mutex
	served  *string // nil until the first sync
	wanted  []int
	busy    bool
	lastErr string
	timer   *time.Timer
}

// New is the tailnet of an office called host there (empty: not on one).
func New(host string) *Tailnet {
	h := os.Getenv("AGENT_OFFICE_SERVE_HELPER")
	if h == "" {
		h = "/usr/local/bin/agent-office-serve"
	}
	return &Tailnet{host: host, helper: h}
}

// Start drops ports a previous office left behind, once the workers' servers are known.
func (t *Tailnet) Start(ports func() []int) {
	if t.host == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.timer = time.AfterFunc(firstSync, func() { t.Sync(ports()) })
}

// Stop stops the first sync, if it hasn't run.
func (t *Tailnet) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
	}
}

// Sync serves exactly these workers' ports on the tailnet, and stops serving any others.
func (t *Tailnet) Sync(ports []int) {
	if t.host == "" {
		return
	}
	if _, err := os.Stat(t.helper); err != nil {
		return
	}
	want := slices.Clone(ports)
	slices.Sort(want)
	want = slices.Compact(want)
	t.mu.Lock()
	t.wanted = want
	if t.busy {
		t.mu.Unlock()
		return
	}
	t.busy = true
	t.mu.Unlock()
	go t.flush()
}

func join(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, " ")
}

// flush runs the helper until what's served is what's wanted: the list can change while it runs
// (each Serve change takes a moment).
func (t *Tailnet) flush() {
	for {
		t.mu.Lock()
		want := t.wanted
		if t.served != nil && *t.served == join(want) {
			t.busy = false
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		err := t.run(append([]string{"sync"}, strings.Fields(join(want))...))
		t.mu.Lock()
		if err != "" {
			if err != t.lastErr {
				log.Printf("[agent-office] couldn't serve workers' servers on the tailnet: %s", err)
			}
			t.lastErr = err
			t.busy = false // the next change tries again
			t.mu.Unlock()
			return
		}
		t.lastErr = ""
		s := join(want)
		t.served = &s
		t.mu.Unlock()
	}
}

func (t *Tailnet) run(args []string) string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, t.helper, args...)
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		if s := strings.TrimSpace(errOut.String()); s != "" {
			return s
		}
		return err.Error()
	}
	return ""
}
