package httpapi

import (
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/auth"
	"github.com/kritnambutt/agent-office/internal/relay"
)

// Request is a request a route answers. Path is the URL's path, decoded; Session is set for
// session routes only.
type Request struct {
	W       http.ResponseWriter
	R       *http.Request
	URL     *url.URL
	Path    string
	Session *auth.Session
}

// Route is one of the office's HTTP routes, as in src/server/http/router.ts: it answers exactly
// Path (or one of Paths), or every path under Prefix, for Method (any when ""). Public routes
// answer anyone; the rest only a signed-in browser, after the sign-in check.
type Route struct {
	Method string
	Paths  []string
	Prefix string
	Public bool
	Handle func(o *Office, r *Request)
}

func (rt Route) matches(method, p string) bool {
	if rt.Method != "" && rt.Method != method {
		return false
	}
	if rt.Prefix != "" {
		return strings.HasPrefix(p, rt.Prefix)
	}
	return slices.Contains(rt.Paths, p)
}

// handler answers with the first route, in order, that matches: the public ones before the
// sign-in check and the rest after it.
func (o *Office) handler(routes []Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				log.Printf("agent-office: %v", err)
				Send(w, 500, map[string]string{"error": "Internal error"})
			}
		}()
		if o.Tunnel(w, r) {
			return
		}
		p, err := url.PathUnescape(r.URL.EscapedPath())
		if err != nil {
			Send(w, 400, map[string]string{"error": "Bad request"})
			return
		}
		req := &Request{W: w, R: r, URL: r.URL, Path: p}
		for _, rt := range routes {
			if rt.Public && rt.matches(r.Method, p) {
				rt.Handle(o, req)
				return
			}
		}
		session := o.Auth.FromRequest(r)
		if session == nil {
			if strings.HasPrefix(p, "/api/") {
				Send(w, 401, map[string]string{"error": "Not logged in"})
				return
			}
			// Back to the 2D view or the replay page after signing in, if that's where they were going.
			to := "/login"
			if p == "/lite" || p == "/replay" || p == "/harness" {
				to = "/login?next=" + p
				if r.URL.RawQuery != "" {
					to = "/login?next=" + url.QueryEscape(p+"?"+r.URL.RawQuery)
				}
			}
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusFound)
			return
		}
		req.Session = session
		for _, rt := range routes {
			if !rt.Public && rt.matches(r.Method, p) {
				rt.Handle(o, req)
				return
			}
		}
	})
}

// Tunnel answers a request that came through a service tunnel (localhost:5173 -> the office), a
// WebSocket's too, by relaying it to that worker's server; false when it's for the office itself.
func (o *Office) Tunnel(w http.ResponseWriter, r *http.Request) bool {
	if o.Services == nil {
		return false
	}
	port, svc, ok, tunneled := relay.Tunneled(r, o.Cfg.Port, o.Cfg.Tailnet, o.Services)
	if !tunneled {
		return false
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		if ok && o.Auth.FromAnyCookie(r) {
			relay.Relay(w, r, svc)
		} else {
			w.Header().Set("Connection", "close")
			w.WriteHeader(http.StatusUnauthorized)
		}
		return true
	}
	switch {
	case r.Method == "POST" && r.URL.RequestURI() == relay.Login:
		login(o, &Request{W: w, R: r, URL: r.URL, Path: relay.Login})
	case !o.Auth.FromAnyCookie(r):
		opts := o.LoginOptions()
		relay.SignInPage(w, port, opts["accounts"], opts["shared"])
	case !ok:
		relay.StoppedPage(w, port)
	default:
		relay.Relay(w, r, svc)
	}
	return true
}
