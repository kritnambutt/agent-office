package phone

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeTailscale answers like the tailscale command, keeping what Serve points at.
type fakeTailscale struct {
	running, certs bool
	needEnable     bool
	proxy          string
	calls          []string
}

const status = `{"BackendState":"%s","CertDomains":%s,"Self":{"DNSName":"mac.tail1234.ts.net."}}`

func (f *fakeTailscale) run(ctx context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch {
	case args[0] == "status":
		state, certs := "Stopped", "null"
		if f.running {
			state = "Running"
		}
		if f.certs {
			certs = `["mac.tail1234.ts.net"]`
		}
		return strings.Replace(strings.Replace(status, "%s", state, 1), "%s", certs, 1), nil
	case len(args) > 1 && args[1] == "status":
		if f.proxy == "" {
			return "{}", nil
		}
		return `{"TCP":{"443":{"HTTPS":true}},"Web":{"mac.tail1234.ts.net:443":{"Handlers":{"/":{"Proxy":"` + f.proxy + `"}}}}}`, nil
	case args[len(args)-1] == "off":
		if f.proxy == "" {
			return "", errors.New("error: handler does not exist")
		}
		f.proxy = ""
		return "", nil
	default:
		if f.needEnable {
			<-ctx.Done()
			return "Serve is not enabled on your tailnet.\nTo enable, visit:\n\n         https://login.tailscale.com/f/serve?node=abc\n", ctx.Err()
		}
		f.proxy = args[len(args)-1]
		return "Available within your tailnet:\n\nhttps://mac.tail1234.ts.net/\n", nil
	}
}

func newPhone(t *testing.T, f *fakeTailscale) *Phone {
	p := New(t.TempDir(), "127.0.0.1", 61431, "")
	p.Find = func() string { return "/bin/tailscale" }
	p.Run = f.run
	return p
}

func TestStatus(t *testing.T) {
	ctx := context.Background()
	if s := New("", "", 1, "office.tail1.ts.net").Status(ctx); s.State != Server || s.URL != "https://office.tail1.ts.net" {
		t.Fatalf("provisioned = %+v", s)
	}
	p := New("", "", 1, "")
	p.Find = func() string { return "" }
	if s := p.Status(ctx); s.State != Missing {
		t.Fatalf("no tailscale = %+v", s)
	}
	f := &fakeTailscale{}
	if s := newPhone(t, f).Status(ctx); s.State != Stopped {
		t.Fatalf("not connected = %+v", s)
	}
	f.running, f.certs = true, true
	if s := newPhone(t, f).Status(ctx); s.State != Off || s.Host != "mac.tail1234.ts.net" || !s.HTTPS || s.URL != "" {
		t.Fatalf("connected = %+v", s)
	}
	f.proxy = "http://127.0.0.1:9999"
	if s := newPhone(t, f).Status(ctx); s.State != Off {
		t.Fatalf("serving another port = %+v", s)
	}
	f.proxy = "http://127.0.0.1:61431"
	if s := newPhone(t, f).Status(ctx); s.State != On || s.URL != "https://mac.tail1234.ts.net" {
		t.Fatalf("serving this office = %+v", s)
	}
}

// On points Serve at the office and is remembered; a new start on another port goes back on.
func TestSetAndResume(t *testing.T) {
	ctx := context.Background()
	f := &fakeTailscale{running: true, certs: true}
	dir := t.TempDir()
	p := New(dir, "0.0.0.0", 61431, "")
	p.Find, p.Run = func() string { return "/bin/tailscale" }, f.run
	if s := p.Set(ctx, true); s.State != On || s.Error != "" {
		t.Fatalf("on = %+v", s)
	}
	if f.proxy != "http://127.0.0.1:61431" || !p.Wanted() {
		t.Fatalf("serving %q, wanted %v", f.proxy, p.Wanted())
	}

	next := New(dir, "127.0.0.1", 62000, "")
	next.Find, next.Run = p.Find, f.run
	next.Resume(ctx)
	if f.proxy != "http://127.0.0.1:62000" {
		t.Fatalf("after a restart Serve points at %q", f.proxy)
	}

	if s := next.Set(ctx, false); s.State != Off || s.Error != "" || next.Wanted() {
		t.Fatalf("off = %+v wanted %v", s, next.Wanted())
	}
	if s := next.Set(ctx, false); s.State != Off || s.Error != "" {
		t.Fatalf("off twice = %+v", s)
	}
	calls := len(f.calls)
	next.Resume(ctx)
	if len(f.calls) != calls {
		t.Fatalf("resume after off ran %v", f.calls[calls:])
	}
}

// A tailnet without Serve turned on: the link to turn it on comes back, and nothing is remembered.
func TestSetNeedsEnabling(t *testing.T) {
	waitEnable = 50 * time.Millisecond
	defer func() { waitEnable = 8 * time.Second }()
	f := &fakeTailscale{running: true, needEnable: true}
	p := newPhone(t, f)
	s := p.Set(context.Background(), true)
	if s.State != Off || s.Enable != "https://login.tailscale.com/f/serve?node=abc" || p.Wanted() {
		t.Fatalf("needs enabling = %+v wanted %v", s, p.Wanted())
	}
}

// What Tailscale printed instead of its status shows in the window.
func TestStatusUnreadable(t *testing.T) {
	p := New("", "", 1, "")
	p.Find = func() string { return "/bin/tailscale" }
	p.Run = func(context.Context, ...string) (string, error) {
		return "The Tailscale GUI failed to start: Cannot run Tailscale GUI. Another instance is already running.\n", nil
	}
	s := p.Status(context.Background())
	if s.State != Stopped || s.Error != "Couldn't read Tailscale's status: The Tailscale GUI failed to start: Cannot run Tailscale GUI. Another instance is already running." {
		t.Fatalf("unreadable = %+v", s)
	}
}
