package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/kritnambutt/agent-office/internal/relay"
)

// The listening half of `agent-office tunnel`: for every web server a worker runs, the same port on
// this computer. What arrives there goes to the office with this client's session and the port it's
// for, and the office relays it to the worker's server (internal/relay), WebSockets included. So
// http://localhost:5173 here is the worker's localhost:5173, for a browser, curl or anything else.

// addresses are both of this computer's own addresses, as `ssh -L` listens on: a browser may try
// either for "localhost".
var addresses = []string{"127.0.0.1", "::1"}

// linger is how long a port stays open once its server is off the office's list. A dev server
// restarting, or the office missing it for one look on a busy machine, isn't the worker stopping
// it; meanwhile the office answers for it with its "not running" page.
const linger = 10 * time.Second

// Events is what the client says as ports open and close.
type Events struct {
	Opened func(Forward)
	Closed func(Forward)
	// Busy: the port can't be opened here (denied: only root may), tried again on every sync.
	Busy func(f Forward, denied bool)
}

type open struct {
	forward Forward
	servers []*http.Server
	goneAt  time.Time
}

// Forwarder listens on the workers' servers' ports.
type Forwarder struct {
	office *Office
	events Events
	skip   map[int]bool
	linger time.Duration

	mu     sync.Mutex
	open   map[int]*open
	busy   map[int]bool
	closed bool
}

// NewForwarder never listens on the ports in skip (the one the office itself is reached on).
func NewForwarder(office *Office, events Events, skip ...int) *Forwarder {
	f := &Forwarder{office: office, events: events, skip: map[int]bool{}, linger: linger, open: map[int]*open{}, busy: map[int]bool{}}
	for _, p := range skip {
		f.skip[p] = true
	}
	return f
}

// Ports is the ports open right now.
func (f *Forwarder) Ports() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []int
	for p := range f.open {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// Sync listens on exactly these servers' ports: opens the new ones, closes the ones that stopped a while ago.
func (f *Forwarder) Sync(items []Forward, now time.Time) {
	wanted := map[int]Forward{}
	var order []int
	for _, it := range items {
		if !f.skip[it.Port] {
			if _, had := wanted[it.Port]; !had {
				order = append(order, it.Port)
			}
			wanted[it.Port] = it
		}
	}
	f.mu.Lock()
	for port, o := range f.open {
		if _, ok := wanted[port]; ok {
			o.goneAt = time.Time{}
			continue
		}
		if o.goneAt.IsZero() {
			o.goneAt = now
		}
		if now.Sub(o.goneAt) < f.linger {
			continue
		}
		shut(o)
		delete(f.open, port)
		f.events.Closed(o.forward)
	}
	for port := range f.busy {
		if _, ok := wanted[port]; !ok {
			delete(f.busy, port)
		}
	}
	f.mu.Unlock()
	for _, port := range order {
		fw := wanted[port]
		f.mu.Lock()
		if cur := f.open[port]; cur != nil {
			cur.forward = fw
			f.mu.Unlock()
			continue
		}
		f.mu.Unlock()
		servers, denied, err := f.listen(port)
		f.mu.Lock()
		if err != nil {
			if !f.busy[port] {
				f.events.Busy(fw, denied)
			}
			f.busy[port] = true
			f.mu.Unlock()
			continue
		}
		if f.closed {
			f.mu.Unlock()
			for _, s := range servers {
				s.Close()
			}
			return
		}
		delete(f.busy, port)
		f.open[port] = &open{forward: fw, servers: servers}
		f.events.Opened(fw)
		f.mu.Unlock()
	}
}

// Close closes every port.
func (f *Forwarder) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for _, o := range f.open {
		shut(o)
	}
	f.open = map[int]*open{}
}

func shut(o *open) {
	for _, s := range o.servers {
		s.Close()
	}
}

// taken says whether something on this computer answers on the port, on either address.
func taken(port int) bool {
	for _, h := range addresses {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(h, strconv.Itoa(port)), time.Second)
		if err == nil {
			c.Close()
			return true
		}
	}
	return false
}

// listen is servers listening on the port, or why it can't be opened on this computer.
func (f *Forwarder) listen(port int) (servers []*http.Server, denied bool, err error) {
	// Asked first: a port taken on every address (0.0.0.0) can still be bound on one of them, and
	// then whatever was there stops getting its own visitors.
	if taken(port) {
		return nil, false, errors.New("taken")
	}
	for i, host := range addresses {
		ln, e := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if e != nil {
			// A computer without IPv6 has no ::1 to listen on, which is fine. Anything else: not ours.
			inUse, deny := errors.Is(e, syscall.EADDRINUSE), errors.Is(e, syscall.EACCES)
			if inUse || deny || i == 0 {
				for _, s := range servers {
					s.Close()
				}
				return nil, deny, e
			}
			continue
		}
		// A long upload or a stream is the worker's server's business, as it would be without the tunnel.
		s := &http.Server{Handler: f.handler(port), ErrorLog: quiet}
		go s.Serve(ln)
		servers = append(servers, s)
	}
	return servers, false, nil
}

// handler sends what arrives to the office: the request as it came, plus this client's session
// and the port. Only a name for this computer is let through as the Host, so a page elsewhere
// can't point a name of its own at the port and read a worker's server through it.
func (f *Forwarder) handler(port int) http.Handler {
	o := f.office
	scheme := "http"
	if o.Secure {
		scheme = "https"
	}
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = scheme, o.Address()
			pr.Out.Header.Set(relay.ServiceHeader, strconv.Itoa(port))
			pr.Out.Header.Set("Cookie", o.Cookie(pr.In.Header.Get("Cookie")))
			// An office at an address of its own is asked for by that name; it gives the worker's
			// server localhost:<port> again. Through an SSH tunnel the Host stays what the browser sent.
			pr.Out.Host = pr.In.Host
			if !o.Local {
				pr.Out.Host = o.Host
			}
		},
		Transport:     o.Transport(),
		FlushInterval: -1,
		ErrorLog:      quiet,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			refuse(w, 502, "agent-office tunnel couldn't reach the office at "+o.Origin+". It keeps trying — reload in a moment.")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !relay.LoopbackName.MatchString(r.Host) {
			refuse(w, 421, fmt.Sprintf("This is localhost:%d, forwarded by agent-office tunnel. Open it as http://localhost:%d.", port, port))
			return
		}
		p.ServeHTTP(w, r)
	})
}

func refuse(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintln(w, text)
}
