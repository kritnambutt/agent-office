// Package phone puts the office where a phone can open it: on the computer's own Tailscale
// network, at https://<computer>.<tailnet>.ts.net, with Tailscale Serve. The office itself keeps
// listening on loopback only; Serve, run by the Tailscale app already on the computer, takes the
// tailnet's https and hands it to the office's port, Host header and all, so the office's own
// sign-in still guards everything. The https is what lets the 2D view go on an iPhone's Home Screen
// and get push notifications.
//
// The desktop app starts the office on a new port each time, so the switch is kept in phone.json in
// the office's data folder, and Resume points Serve at the new port when the office starts. An
// office that provision.sh put on a tailnet (AGENT_OFFICE_TAILSCALE_HOST) is there already, and
// only says so.
package phone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/tscli"
)

// The states a Status can be in.
const (
	Server  = "server"  // provision.sh put the office on a tailnet: nothing to switch
	Missing = "missing" // no tailscale command on this computer
	Stopped = "stopped" // Tailscale is installed but not connected
	Off     = "off"     // connected, and Serve isn't pointing at this office
	On      = "on"      // the office is on the tailnet at URL
)

// Status is where the office stands for a phone.
type Status struct {
	State string `json:"state"`
	// URL is what the phone opens (https), once the office is on the tailnet.
	URL string `json:"url,omitempty"`
	// Host is the computer's name on the tailnet.
	Host string `json:"host,omitempty"`
	// HTTPS says whether the tailnet hands out certificates (HTTPS Certificates in its DNS settings).
	HTTPS bool `json:"https"`
	// Enable is a link to turn on what Serve needs, when Tailscale gives one.
	Enable string `json:"enable,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Runner runs the tailscale command and gives back what it printed.
type Runner func(ctx context.Context, args ...string) (string, error)

// Phone is one office's switch.
type Phone struct {
	file, tailnet, host string
	port                int
	// Run runs tailscale; "" from Find means there's none.
	Run  Runner
	Find func() string
	mu   sync.Mutex
}

// New is the switch for an office listening on host and port, keeping it in dataDir; tailnet is
// AGENT_OFFICE_TAILSCALE_HOST ("" unless provision.sh set it).
func New(dataDir, host string, port int, tailnet string) *Phone {
	if host == "" || host == "0.0.0.0" || host == "::" || host == "localhost" {
		host = "127.0.0.1"
	}
	p := &Phone{tailnet: tailnet, host: host, port: port, Find: Find}
	if dataDir != "" {
		p.file = filepath.Join(dataDir, "phone.json")
	}
	p.Run = func(ctx context.Context, args ...string) (string, error) {
		bin := p.Find()
		if bin == "" {
			return "", errMissing
		}
		// Every call has an end: a tailscale that never answers (the Mac app's CLI waiting on the
		// app, Serve waiting on the tailnet) must not hold the Pair a phone window on "Working…".
		ctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		var out, errOut bytes.Buffer
		cmd := tscli.Command(ctx, bin, args...)
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		if err != nil && strings.TrimSpace(errOut.String()) != "" {
			err = errors.New(strings.TrimSpace(errOut.String()))
		}
		return out.String() + errOut.String(), err
	}
	return p
}

var errMissing = errors.New("tailscale isn't installed")

// callTimeout is the longest any one tailscale command may take.
var callTimeout = 10 * time.Second

// Find is the tailscale command (internal/tscli): "" when there's none.
func Find() string { return tscli.Find() }

// self is what `tailscale status --json` says of this computer.
type self struct {
	BackendState string   `json:"BackendState"`
	CertDomains  []string `json:"CertDomains"`
	Self         *struct {
		DNSName string `json:"DNSName"`
	} `json:"Self"`
}

// serveConfig is the part of `tailscale serve status --json` that says where port 443's root goes.
type serveConfig struct {
	Web map[string]struct {
		Handlers map[string]struct {
			Proxy string `json:"Proxy"`
		} `json:"Handlers"`
	} `json:"Web"`
}

func (p *Phone) target() string {
	return "http://" + net.JoinHostPort(p.host, strconv.Itoa(p.port))
}

// Status is where the office stands now.
func (p *Phone) Status(ctx context.Context) Status {
	if p.tailnet != "" {
		return Status{State: Server, URL: "https://" + p.tailnet, Host: p.tailnet, HTTPS: true}
	}
	if p.Find() == "" {
		return Status{State: Missing}
	}
	out, err := p.Run(ctx, "status", "--json")
	var st self
	if jerr := json.Unmarshal([]byte(out), &st); jerr != nil {
		// Say what Tailscale said instead, so the window shows something to go on.
		msg := "Couldn't read Tailscale's status"
		if err != nil {
			msg = err.Error()
		} else if said := firstLine(out); said != "" {
			msg += ": " + said
		}
		return Status{State: Stopped, Error: msg}
	}
	if st.BackendState != "Running" || st.Self == nil || st.Self.DNSName == "" {
		return Status{State: Stopped}
	}
	host := strings.TrimSuffix(strings.ToLower(st.Self.DNSName), ".")
	s := Status{State: Off, Host: host, HTTPS: len(st.CertDomains) > 0}
	if p.serving(ctx, host) {
		s.State, s.URL = On, "https://"+host
	}
	return s
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if len(line) > 160 {
		line = line[:160] + "…"
	}
	return line
}

// serving says whether Serve sends https://host/ to this office.
func (p *Phone) serving(ctx context.Context, host string) bool {
	out, err := p.Run(ctx, "serve", "status", "--json")
	if err != nil {
		return false
	}
	var sc serveConfig
	if json.Unmarshal([]byte(out), &sc) != nil {
		return false
	}
	h, ok := sc.Web[host+":443"]
	if !ok {
		return false
	}
	return strings.TrimSuffix(h.Handlers["/"].Proxy, "/") == p.target()
}

// enableLink finds the link Tailscale prints when Serve needs turning on for the tailnet.
var enableLink = regexp.MustCompile(`https://login\.tailscale\.com/\S+`)

// waitEnable is how long Set gives Serve: past it, Serve is waiting on someone to turn it on.
var waitEnable = 8 * time.Second

// Set puts the office on the tailnet, or takes it off, and remembers which for the next start.
func (p *Phone) Set(ctx context.Context, on bool) Status {
	if p.tailnet != "" {
		return p.Status(ctx)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	enable, fail := "", ""
	if on {
		enable, fail = p.serve(ctx)
	} else {
		// Taking off what isn't there fails too: the status after says whether it's gone.
		_, _ = p.Run(ctx, "serve", "--https=443", "off")
	}
	s := p.Status(ctx)
	if (s.State == On) == on {
		p.save(on)
		return s
	}
	switch {
	case enable != "":
		s.Enable = enable
	case fail != "":
		s.Error = fail
	case on:
		s.Error = "Tailscale didn't put the office on the tailnet"
	default:
		s.Error = "Tailscale still serves the office"
	}
	return s
}

// serve points https://<computer>/ at the office. When the tailnet hasn't turned Serve on yet,
// Tailscale prints a link to do it and waits: the link comes back for the page to show.
func (p *Phone) serve(ctx context.Context) (enable, fail string) {
	ctx, cancel := context.WithTimeout(ctx, waitEnable)
	defer cancel()
	out, err := p.Run(ctx, "serve", "--bg", "--yes", "--https=443", p.target())
	if link := enableLink.FindString(out); link != "" {
		return link, ""
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", "Tailscale didn't answer in time"
		}
		return "", err.Error()
	}
	return "", ""
}

type saved struct {
	Serve bool `json:"serve"`
}

func (p *Phone) save(on bool) {
	if p.file == "" {
		return
	}
	b, _ := json.Marshal(saved{Serve: on})
	_ = os.WriteFile(p.file, b, 0o600)
}

// Wanted says whether the office was put on the tailnet before.
func (p *Phone) Wanted() bool {
	if p.file == "" || p.tailnet != "" {
		return false
	}
	b, err := os.ReadFile(p.file)
	var s saved
	return err == nil && json.Unmarshal(b, &s) == nil && s.Serve
}

// Resume points Serve at this office's port if it was on before: run it once the office listens.
func (p *Phone) Resume(ctx context.Context) {
	if !p.Wanted() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if s := p.Status(ctx); s.State != Off {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if enable, fail := p.serve(ctx); enable != "" || fail != "" {
		if enable != "" {
			fail = "turn on Serve for the tailnet at " + enable
		}
		fmt.Fprintf(os.Stderr, "agent-office: couldn't put the office back on Tailscale for phones: %s\n", fail)
	}
}
