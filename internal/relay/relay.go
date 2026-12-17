// Package relay is service tunnels (src/server/relay.ts): `ssh -L 5173:localhost:4600 office@box`
// lands on the office's own port, and the browser's Host header (localhost:5173) says which worker
// server it's for. So teammates reach every service through the one port their SSH key may already
// forward to, and only while signed in to the office. On a Tailscale network it's
// https://<office>.ts.net:5173 instead, which Tailscale Serve points at the office's port too
// (internal/tailnet). `agent-office tunnel` opens every worker's server on someone's computer by
// itself, and names the port in a header.
package relay

import (
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/auth"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	// relayed is set on everything the office relays, so a server that proxies back to the office can't loop.
	relayed = "X-Agent-Office-Relay"
	// ServiceHeader names the worker's server a request from `agent-office tunnel` is for: it
	// reaches the office at whatever address the office has, where the Host header can't always say.
	ServiceHeader = "X-Agent-Office-Service"
	// ForwardsPath is where `agent-office tunnel` asks for the list of servers.
	ForwardsPath = "/api/services"
	// Login is where the sign-in page posts; the office answers it on service tunnels only.
	Login = "/__agent-office/login"
)

var (
	loopbackHost = regexp.MustCompile(`(?i)^(?:localhost|127\.0\.0\.1|\[::1\]|[a-z0-9-]+\.localhost):(\d{1,5})$`)
	// LoopbackName is a Host a browser on this computer would send, with or without a port.
	LoopbackName = regexp.MustCompile(`(?i)^(?:localhost|127\.0\.0\.1|\[::1\]|[a-z0-9-]+\.localhost)(?::\d{1,5})?$`)
	digits       = regexp.MustCompile(`^\d{1,5}$`)
)

// tailnetPort is "agent-office.tail1234.ts.net:5173" -> 5173, for the office's own name on the tailnet.
func tailnetPort(host, tailnet string) int {
	i := strings.LastIndex(host, ":")
	if tailnet == "" || i <= 0 || strings.ToLower(host[:i]) != tailnet {
		return 0
	}
	n, _ := strconv.Atoi(host[i+1:])
	return n
}

// TunneledPort is the service port a request came in for, when it came through a service tunnel
// or the tailnet; 0 when it's for the office.
func TunneledPort(r *http.Request, officePort int, tailnet string) int {
	if r.Header.Get(relayed) != "" {
		return 0
	}
	port := 0
	if m := loopbackHost.FindStringSubmatch(r.Host); m != nil {
		port, _ = strconv.Atoi(m[1])
	} else {
		port = tailnetPort(r.Host, tailnet)
	}
	if port == officePort {
		return 0
	}
	return port
}

// Lookup is the worker's server on a port: ok when one serves it, gone when one did lately.
type Lookup func(port int) (svc protocol.ServiceInfo, ok, gone bool)

// Tunneled is the worker's server a request is for: tunneled is false when it's for the office
// itself, and ok false when nothing serves the port now. A request the tunnel client sent is never
// for the office, whatever else it says and even when nothing serves the port it names: it carries
// the client's own session, and the page that made it is a worker's. (It can't loop: what the
// office relays never has the header.)
func Tunneled(r *http.Request, officePort int, tailnet string, lookup Lookup) (port int, svc protocol.ServiceInfo, ok, tunneled bool) {
	if named, has := r.Header[http.CanonicalHeaderKey(ServiceHeader)]; has {
		if len(named) == 1 && digits.MatchString(named[0]) {
			port, _ = strconv.Atoi(named[0])
		}
		if port != officePort {
			svc, ok, _ = lookup(port)
		}
		return port, svc, ok, true
	}
	port = TunneledPort(r, officePort, tailnet)
	if port == 0 {
		return 0, svc, false, false
	}
	svc, ok, gone := lookup(port)
	if !ok && !gone {
		return 0, svc, false, false
	}
	return port, svc, ok, true
}

// Relay sends the request (a WebSocket's too: hot reload and the like) to the worker's server.
func Relay(w http.ResponseWriter, r *http.Request, svc protocol.ServiceInfo) {
	port := int(svc.Port)
	target := net.JoinHostPort(svc.Host, strconv.Itoa(port))
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", target
			pr.Out.Header.Set(relayed, "1")
			pr.Out.Header.Del(ServiceHeader)
			// From the tailnet, the server gets the Host it would through a tunnel: dev servers
			// like Vite refuse names they don't know. X-Forwarded-Host (set by Tailscale Serve)
			// still has the real one.
			pr.Out.Host = pr.In.Host
			if !loopbackHost.MatchString(pr.In.Host) {
				pr.Out.Host = fmt.Sprintf("localhost:%d", port)
			}
			if c := auth.WithoutOfficeCookies(pr.In.Header.Get("Cookie")); c != "" {
				pr.Out.Header.Set("Cookie", c)
			} else {
				pr.Out.Header.Del("Cookie")
			}
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			page(w, 502, "Not answering", fmt.Sprintf("The server on port %d (<code>%s</code>) didn't answer. It may be restarting — try again in a moment.", port, html.EscapeString(svc.Command)), "")
		},
	}
	p.ServeHTTP(w, r)
}

const style = `body{margin:0;min-height:100vh;display:grid;place-items:center;background:#bfe3ff;font:16px/1.5 Nunito,ui-rounded,system-ui,sans-serif;color:#2b2d42}
main{background:#fffaf3;border:3px solid #2b2d42;border-radius:18px;box-shadow:0 6px 0 #2b2d42;padding:28px 32px;max-width:440px;margin:16px}
h1{margin:0 0 8px;font-size:22px}p{margin:0 0 14px}code{background:#f1e7d8;border-radius:6px;padding:1px 5px}
form{display:flex;flex-wrap:wrap;gap:8px}input{flex:1;min-width:0;font:inherit;padding:8px 12px;border:2px solid #2b2d42;border-radius:10px}
button{font:inherit;font-weight:800;padding:8px 16px;border:2px solid #2b2d42;border-radius:10px;background:#ffd166;cursor:pointer}
.err{color:#c1121f;font-weight:700;min-height:1.5em;margin:10px 0 0}`

func page(w http.ResponseWriter, status int, title, body, script string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'")
	h.Set("X-Frame-Options", "DENY")
	w.WriteHeader(status)
	if script != "" {
		script = "<script>" + script + "</script>"
	}
	fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s · Agent Office</title><style>%s</style></head><body><main><h1>%s</h1>%s</main>%s</body></html>`,
		html.EscapeString(title), style, html.EscapeString(title), body, script)
}

// SignInPage asks for a name when there are accounts, a password always.
func SignInPage(w http.ResponseWriter, port int, accounts, shared bool) {
	askName := accounts || !shared
	how := "the office password"
	if askName {
		how = "your name and password"
		if shared {
			how = "your name and password (or just the office password)"
		}
	}
	form := ""
	if askName {
		ph, req := "Your name", " required"
		if shared {
			ph, req = "Your name (optional)", ""
		}
		form = fmt.Sprintf(`<input id="name" placeholder="%s" autocomplete="username"%s autofocus>`, ph, req)
	}
	pwPh, pwFocus := "Office password", " autofocus"
	if askName {
		pwPh, pwFocus = "Password", ""
	}
	form += fmt.Sprintf(`<input id="pw" type="password" placeholder="%s" autocomplete="current-password"%s>`, pwPh, pwFocus)
	login, _ := json.Marshal(Login)
	page(w, 401, "🔒 Sign in to the office",
		fmt.Sprintf("<p>This is a worker's server on port %d, reached through the office. Sign in with %s to see it.</p>\n<form id=\"f\">%s<button>Sign in</button></form><p class=\"err\" id=\"err\"></p>", port, how, form),
		`document.getElementById('f').addEventListener('submit',async(e)=>{e.preventDefault();const err=document.getElementById('err');err.textContent='';const n=document.getElementById('name');
try{const r=await fetch(`+string(login)+`,{method:'POST',headers:{'content-type':'application/json'},body:JSON.stringify({name:n?n.value:'',password:document.getElementById('pw').value})});
if(r.ok)location.reload();else err.textContent=(await r.json().catch(()=>({}))).error||'Sign-in failed'}catch{err.textContent='Could not reach the office'}})`)
}

// StoppedPage is for a port whose server stopped.
func StoppedPage(w http.ResponseWriter, port int) {
	page(w, 503, "💤 Not running", fmt.Sprintf("<p>Nothing is serving port %d right now. The worker may have stopped its server — check the 🌐 Services board in the office, or ask the worker to start it again.</p>", port), "")
}
