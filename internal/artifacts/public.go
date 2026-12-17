package artifacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FunnelPort is the port the public links get on the internet: one of the three Funnel allows, and
// not 443, which `tailscale serve` may already give the whole office on the tailnet.
const FunnelPort = 8443

// ServePublic answers /p/<token> with that public artifact, and 404 for everything else: all the
// public-only listener answers, and the office's own route for public links.
func ServePublic(s *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.URL.Path, "/p/")
		token = strings.TrimSuffix(token, "/")
		if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			http.NotFound(w, r)
			return
		}
		a, found := s.ByToken(token)
		var body []byte
		var err error
		if found {
			body, err = s.Content(a.ID)
		}
		if !found || err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(notShared))
			return
		}
		s.Opened(a.ID)
		Serve(w, a, body, false, r.URL.Query().Get("download") == "1")
	}
}

const notShared = `<!DOCTYPE html><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Not shared</title>
<body style="font:16px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;color:#555"><p>This page isn't shared any more, or the link is wrong.</p></body>`

// Public is the listener Tailscale Funnel points at: on loopback, on a port kept between restarts
// (Funnel remembers it), answering public artifacts only. Nothing else of the office is reachable
// through it.
type Public struct {
	Port   int
	Funnel *Funnel
	srv    *http.Server
}

// StartPublic starts the public-only listener for the store, and its Funnel.
func StartPublic(s *Store, dataDir string) *Public {
	portFile := filepath.Join(dataDir, "artifacts-public-port")
	var ln net.Listener
	if b, err := os.ReadFile(portFile); err == nil {
		if last, _ := strconv.Atoi(strings.TrimSpace(string(b))); last > 0 {
			ln, _ = net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(last)))
		}
	}
	if ln == nil {
		var err error
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return &Public{Funnel: NewFunnel(0, nil)}
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = os.WriteFile(portFile, []byte(strconv.Itoa(port)), 0o600)
	p := &Public{Port: port, srv: &http.Server{Handler: ServePublic(s), ReadHeaderTimeout: 20 * time.Second}}
	go func() { _ = p.srv.Serve(ln) }()
	p.Funnel = NewFunnel(port, nil)
	go p.Funnel.Refresh()
	return p
}

// Close stops the listener (Funnel stays as it was, for the next office on the same port).
func (p *Public) Close() {
	if p != nil && p.srv != nil {
		_ = p.srv.Close()
	}
}

// Runner runs a command and returns what it printed (stdout and stderr together).
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// FunnelState is what the harness shows of the Funnel.
type FunnelState struct {
	// Available says Tailscale's command is on this computer.
	Available bool `json:"available"`
	On        bool `json:"on"`
	Busy      bool `json:"busy,omitempty"`
	// URL is where public links start when it's on, https://<machine>.<tailnet>.ts.net:8443.
	URL   string `json:"url,omitempty"`
	Error string `json:"error,omitempty"`
	// EnableURL is the page where the tailnet's owner turns Funnel on, when Tailscale asked for that.
	EnableURL string `json:"enableUrl,omitempty"`
}

// Funnel turns Tailscale Funnel on and off for the public-only listener.
type Funnel struct {
	port int
	run  Runner
	cli  string

	mu    sync.Mutex
	state FunnelState
}

// NewFunnel is the Funnel for a listener on port; run nil runs commands for real.
func NewFunnel(port int, run Runner) *Funnel {
	if run == nil {
		run = execRunner
	}
	f := &Funnel{port: port, run: run, cli: findTailscale()}
	f.state.Available = f.cli != "" && port > 0
	return f
}

// tailscaleCLIs are where Tailscale's command is when it isn't on PATH: the Mac app's, and Homebrew's.
var tailscaleCLIs = []string{"/Applications/Tailscale.app/Contents/MacOS/Tailscale", "/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale", "/usr/bin/tailscale"}

func findTailscale() string {
	if p := os.Getenv("AGENT_OFFICE_TAILSCALE_CLI"); p != "" {
		return p
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	for _, p := range tailscaleCLIs {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// State is the Funnel as last seen.
func (f *Funnel) State() FunnelState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

// Refresh reads whether the Funnel points at this listener now.
func (f *Funnel) Refresh() FunnelState {
	if !f.State().Available {
		return f.State()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := f.run(ctx, f.cli, "funnel", "status", "--json")
	f.mu.Lock()
	defer f.mu.Unlock()
	if err != nil {
		f.state.On, f.state.URL = false, ""
		return f.state
	}
	f.state.URL, f.state.On = funnelURL(out, f.port)
	return f.state
}

// funnelURL reads `tailscale funnel status --json` for a Funnel on FunnelPort pointing at port.
func funnelURL(status []byte, port int) (string, bool) {
	var cfg struct {
		Web map[string]struct {
			Handlers map[string]struct {
				Proxy string `json:"Proxy"`
			} `json:"Handlers"`
		} `json:"Web"`
		AllowFunnel map[string]bool `json:"AllowFunnel"`
	}
	if json.Unmarshal(status, &cfg) != nil {
		return "", false
	}
	for hostPort, on := range cfg.AllowFunnel {
		if !on || !strings.HasSuffix(hostPort, ":"+strconv.Itoa(FunnelPort)) {
			continue
		}
		h, ok := cfg.Web[hostPort].Handlers["/"]
		if ok && strings.HasSuffix(strings.TrimRight(h.Proxy, "/"), ":"+strconv.Itoa(port)) {
			return "https://" + hostPort, true
		}
	}
	return "", false
}

var enableLink = regexp.MustCompile(`https://login\.tailscale\.com/\S+`)

// Set turns the Funnel on (pointing FunnelPort at the listener) or off. Tailscale waits, when Funnel
// isn't allowed on the tailnet yet, for someone to allow it: Set gives up after a while and hands
// back the page to do that on.
func (f *Funnel) Set(on bool) FunnelState {
	f.mu.Lock()
	if !f.state.Available || f.state.Busy {
		defer f.mu.Unlock()
		return f.state
	}
	f.state.Busy, f.state.Error, f.state.EnableURL = true, "", ""
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	https := fmt.Sprintf("--https=%d", FunnelPort)
	args := []string{"funnel", "--bg", "--yes", https, fmt.Sprintf("http://127.0.0.1:%d", f.port)}
	if !on {
		args = []string{"funnel", "--yes", https, "off"}
	}
	out, err := f.run(ctx, f.cli, args...)
	state := f.Refresh()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.Busy = false
	if state.On != on {
		f.state.EnableURL = enableLink.FindString(string(out))
		switch {
		case f.state.EnableURL != "":
			f.state.Error = "Funnel isn't allowed on your tailnet yet: open the link, allow it, then turn it on again."
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			f.state.Error = "Tailscale didn't answer in time. Is it running and signed in?"
		case err != nil:
			f.state.Error = "tailscale: " + lastLine(string(out), err)
		}
	}
	return f.state
}

func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}
