package tunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/kritnambutt/agent-office/internal/config"
	"github.com/kritnambutt/agent-office/internal/httpapi"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func get(t *testing.T, port int, path string, h map[string]string) (int, string, error) {
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d%s", port, path), nil)
	req.Host = fmt.Sprintf("localhost:%d", port)
	for k, v := range h {
		if strings.EqualFold(k, "host") {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), nil
}

// A worker's server and the office in front of it. Both are on this computer, so the port the office
// says the server is on (port, which the client opens here) isn't the one it really listens on.
func TestTunnel(t *testing.T) {
	var seen []http.Header
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "websocket" {
			c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			_, m, _ := c.Read(r.Context())
			c.Write(r.Context(), websocket.MessageText, m)
			c.Close(websocket.StatusNormalClosure, "")
			return
		}
		h := r.Header.Clone()
		h.Set("Host", r.Host)
		seen = append(seen, h)
		fmt.Fprintf(w, "worker %s %s", r.Method, r.URL.RequestURI())
	}))
	defer worker.Close()
	wu, _ := url.Parse(worker.URL)
	real, _ := strconv.Atoi(wu.Port())
	port := freePort(t)
	live := true

	home := t.TempDir()
	cfg, err := config.Load([]string{"--home", home, "--password", "hunter2"}, config.Env(func(string) (string, bool) { return "", false }), home)
	if err != nil {
		t.Fatal(err)
	}
	o := httpapi.New(cfg, fstest.MapFS{})
	o.Services = func(p int) (protocol.ServiceInfo, bool, bool) {
		if p == port && live {
			return protocol.ServiceInfo{Port: float64(real), Host: "127.0.0.1", Command: "vite"}, true, false
		}
		return protocol.ServiceInfo{}, false, p == port
	}
	o.Forwards = func() any {
		items := []Forward{}
		if live {
			items = append(items, Forward{Port: port, Title: "Vite App", Command: "vite", Worker: "Byte", Floor: "acme"})
		}
		return map[string]any{"port": cfg.Port, "items": items}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.Tunnel(w, r) {
			return
		}
		o.Handler().ServeHTTP(w, r)
	}))
	defer srv.Close()
	su, _ := url.Parse(srv.URL)
	cfg.Port, _ = strconv.Atoi(su.Port())
	office := NewOffice(su, false)
	defer office.Close()

	if !office.Up() {
		t.Fatal("not up")
	}
	if a, s, _ := office.LoginOptions(); a || !s {
		t.Fatal(a, s)
	}
	if _, err := office.Forwards(); err != errSignedOut {
		t.Fatal(err)
	}
	if why, _ := office.SignIn("", "wrong"); why != "Wrong password" {
		t.Fatal(why)
	}
	if why, _ := office.SignIn("", "hunter2"); why != "" {
		t.Fatal(why)
	}
	list, err := office.Forwards()
	if want := []Forward{{Port: port, Title: "Vite App", Command: "vite", Worker: "Byte", Floor: "acme"}}; err != nil || !reflect.DeepEqual(list, want) {
		t.Fatal(list, err)
	}

	var events []string
	fw := NewForwarder(office, Events{
		Opened: func(f Forward) { events = append(events, fmt.Sprint("opened ", f.Port)) },
		Closed: func(f Forward) { events = append(events, fmt.Sprint("closed ", f.Port)) },
		Busy:   func(f Forward, denied bool) { events = append(events, fmt.Sprint("busy ", f.Port, denied)) },
	}, office.Port)
	fw.linger = 0
	defer fw.Close()
	fw.Sync(list, time.Now())
	if !reflect.DeepEqual(events, []string{fmt.Sprint("opened ", port)}) || !reflect.DeepEqual(fw.Ports(), []int{port}) {
		t.Fatal(events, fw.Ports())
	}
	if code, body, err := get(t, port, "/hello?x=1", map[string]string{"Cookie": "mine=1"}); err != nil || code != 200 || body != "worker GET /hello?x=1" {
		t.Fatal(code, body, err)
	}
	h := seen[len(seen)-1]
	if h.Get("Host") != fmt.Sprintf("localhost:%d", port) || h.Get("Cookie") != "mine=1" || h.Get(strings.ToLower("X-Agent-Office-Service")) != "" {
		t.Fatalf("worker saw %v", h)
	}
	// Hot reload: a WebSocket goes through too.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://localhost:%d/hmr", port), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Write(ctx, websocket.MessageText, []byte("ping"))
	if _, m, err := c.Read(ctx); err != nil || string(m) != "ping" {
		t.Fatal(string(m), err)
	}
	c.CloseNow()
	// A page elsewhere pointing a name of its own at the port.
	if code, _, _ := get(t, port, "/", map[string]string{"Host": fmt.Sprintf("evil.example:%d", port)}); code != 421 {
		t.Fatal(code)
	}
	// The client's requests never get the office's own pages, even for a server that stopped.
	live = false
	if code, body, _ := get(t, port, "/api/services", nil); code != 503 || !strings.Contains(body, "Not running") {
		t.Fatal(code, body)
	}
	// Signed out: the sign-in page, and nothing reaches the worker.
	before := len(seen)
	live = true
	if code, body, _ := get(t, cfg.Port, "/", map[string]string{"Host": fmt.Sprintf("localhost:%d", port)}); code != 401 || !strings.Contains(body, "Sign in to the office") || len(seen) != before {
		t.Fatal(code, body)
	}
	live = false
	fw.Sync(nil, time.Now())
	if !reflect.DeepEqual(events, []string{fmt.Sprint("opened ", port), fmt.Sprint("closed ", port)}) {
		t.Fatal(events)
	}
	if _, _, err := get(t, port, "/", nil); err == nil {
		t.Fatal("still open")
	}
}

func TestTakenPort(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	var events []string
	o := NewOffice(&url.URL{Scheme: "http", Host: "localhost:1"}, false)
	fw := NewForwarder(o, Events{Opened: func(f Forward) { events = append(events, "opened") }, Busy: func(f Forward, d bool) { events = append(events, fmt.Sprint("busy ", d)) }}, 1)
	defer fw.Close()
	fw.Sync([]Forward{{Port: port}, {Port: 1}}, time.Now())
	fw.Sync([]Forward{{Port: port}}, time.Now())
	if !reflect.DeepEqual(events, []string{"busy false"}) {
		t.Fatal(events)
	}
	ln.Close()
	fw.Sync([]Forward{{Port: port}}, time.Now())
	if !reflect.DeepEqual(events, []string{"busy false", "opened"}) {
		t.Fatal(events)
	}
}

func TestArgs(t *testing.T) {
	env := func(string) string { return "" }
	if o, err := ParseArgs([]string{"--help"}, env); o != nil || err != nil {
		t.Fatal(o, err)
	}
	o, err := ParseArgs([]string{"office@203.0.113.7", "-p", "4700", "--office-port", "4601", "--name", "cody", "--password", "pw", "--no-open", "--", "-i", "key"}, env)
	if err != nil || o.Where != "office@203.0.113.7" || o.Port != 4700 || o.OfficePort != 4601 || *o.Credentials.Name != "cody" || *o.Credentials.Password != "pw" || o.Open || !reflect.DeepEqual(o.SSH, []string{"-i", "key"}) {
		t.Fatalf("%+v %v", o, err)
	}
	for _, bad := range [][]string{{"-p"}, {"-p", "0"}, {"--what"}, {"a", "b"}} {
		if _, err := ParseArgs(bad, env); err == nil {
			t.Error(bad)
		}
	}
	for where, want := range map[string]string{"office@203.0.113.7": "", "ssh://office@host:2222": "", "http://localhost:4600": "http://localhost:4600", "https://office.example.com/": "https://office.example.com"} {
		u, _ := OfficeURL(where)
		got := ""
		if u != nil {
			got = NewOffice(u, false).Origin
		}
		if got != want {
			t.Errorf("%s: %q", where, got)
		}
	}
	if !NewOffice(&url.URL{Scheme: "http", Host: "[::1]:4600"}, false).Local || NewOffice(&url.URL{Scheme: "https", Host: "office.example.com"}, false).Local {
		t.Fatal("local")
	}
	if got := SSHArgs("office@h", 4700, 4600, []string{"-i", "k"}); strings.Join(got, " ") != "-N -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -L 4700:localhost:4600 -i k office@h" {
		t.Fatal(got)
	}
}
