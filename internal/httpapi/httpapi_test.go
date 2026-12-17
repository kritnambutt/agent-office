package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kritnambutt/agent-office/internal/config"
)

var bundle = fstest.MapFS{
	"index.html":           {Data: []byte("<!doctype html><title>office</title>")},
	"login.html":           {Data: []byte("<!doctype html><title>login</title>")},
	"lite.html":            {Data: []byte("<!doctype html><title>lite</title>")},
	"assets/app-1.js":      {Data: []byte("console.log(1)")},
	"assets/style.css":     {Data: []byte("body{}")},
	"manifest.webmanifest": {Data: []byte(`{"name":"Agent Office"}`)},
	"sw.js":                {Data: []byte("self.addEventListener('push', () => {})")},
}

func office(t *testing.T) (*Office, *httptest.Server) {
	t.Helper()
	home := t.TempDir()
	cfg, err := config.Load([]string{"--home", home, "--password", "hunter2"}, config.Env(func(string) (string, bool) { return "", false }), home)
	if err != nil {
		t.Fatal(err)
	}
	o := New(cfg, bundle)
	srv := httptest.NewServer(o.Handler())
	t.Cleanup(srv.Close)
	return o, srv
}

type client struct {
	t   *testing.T
	srv *httptest.Server
	c   *http.Client
}

func newClient(t *testing.T, srv *httptest.Server) *client {
	jar := &cookieJar{m: map[string]*http.Cookie{}}
	return &client{t, srv, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// cookieJar keeps cookies whatever the port, as a browser does for localhost.
type cookieJar struct{ m map[string]*http.Cookie }

func (j *cookieJar) SetCookies(_ *url.URL, cs []*http.Cookie) {
	for _, c := range cs {
		if c.MaxAge < 0 {
			delete(j.m, c.Name)
		} else {
			j.m[c.Name] = c
		}
	}
}

func (j *cookieJar) Cookies(*url.URL) []*http.Cookie {
	out := []*http.Cookie{}
	for _, c := range j.m {
		out = append(out, c)
	}
	return out
}

func (c *client) do(method, path, body string) (*http.Response, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestSignedOutBrowserIsSentToLogin(t *testing.T) {
	_, srv := office(t)
	c := newClient(t, srv)
	for path, want := range map[string]string{"/": "/login", "/lite": "/login?next=/lite", "/replay": "/login?next=/replay", "/replay?view=spend": "/login?next=%2Freplay%3Fview%3Dspend", "/anything": "/login"} {
		res, _ := c.do("GET", path, "")
		if res.StatusCode != 302 || res.Header.Get("Location") != want {
			t.Errorf("GET %s = %d %q, want 302 %q", path, res.StatusCode, res.Header.Get("Location"), want)
		}
	}
	if res, body := c.do("GET", "/api/whoami", ""); res.StatusCode != 401 || !strings.Contains(body, "Not logged in") {
		t.Errorf("whoami signed out = %d %s", res.StatusCode, body)
	}
	if res, body := c.do("GET", "/login", ""); res.StatusCode != 200 || !strings.Contains(body, "login") || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("login page = %d %q %q", res.StatusCode, body, res.Header.Get("Cache-Control"))
	}
	if res, _ := c.do("GET", "/assets/app-1.js", ""); res.StatusCode != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("asset = %d %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	if res, body := c.do("GET", "/api/health", ""); res.StatusCode != 200 || body != `{"ok":true}` {
		t.Errorf("health = %d %s", res.StatusCode, body)
	}
}

func TestPasswordSignsInAndOut(t *testing.T) {
	_, srv := office(t)
	c := newClient(t, srv)
	if res, body := c.do("POST", "/api/login", `{"password":"nope"}`); res.StatusCode != 401 || !strings.Contains(body, "Wrong password") {
		t.Fatalf("wrong password = %d %s", res.StatusCode, body)
	}
	res, _ := c.do("POST", "/api/login", `{"password":"hunter2"}`)
	if res.StatusCode != 200 {
		t.Fatalf("login = %d", res.StatusCode)
	}
	set := res.Header.Get("Set-Cookie")
	if !strings.HasPrefix(set, "ao_session_") || !strings.Contains(set, "HttpOnly") || !strings.Contains(set, "SameSite=Lax") {
		t.Fatalf("Set-Cookie %q", set)
	}
	// Byte for byte what the Node office sends, key order included.
	if res, body := c.do("GET", "/api/whoami", ""); res.StatusCode != 200 || body != `{"ok":true,"me":{"admin":true}}` {
		t.Fatalf("whoami = %d %s", res.StatusCode, body)
	}
	if res, body := c.do("GET", "/", ""); res.StatusCode != 200 || !strings.Contains(body, "office") {
		t.Fatalf("/ signed in = %d %s", res.StatusCode, body)
	}
	if res, body := c.do("GET", "/missing.txt", ""); res.StatusCode != 404 || body != "Not found" {
		t.Fatalf("missing = %d %s", res.StatusCode, body)
	}
	c.do("POST", "/api/logout", "")
	if res, _ := c.do("GET", "/api/whoami", ""); res.StatusCode != 401 {
		t.Fatalf("whoami after logout = %d", res.StatusCode)
	}
}

func TestSignInLinkWorksOnce(t *testing.T) {
	o, srv := office(t)
	key := strings.TrimPrefix(o.SignInLink(), "/login#key=")
	c := newClient(t, srv)
	if res, _ := c.do("POST", "/api/link", `{"key":"`+key+`"}`); res.StatusCode != 200 {
		t.Fatalf("link = %d", res.StatusCode)
	}
	if res, _ := c.do("GET", "/api/whoami", ""); res.StatusCode != 200 {
		t.Fatalf("whoami via link = %d", res.StatusCode)
	}
	if res, _ := newClient(t, srv).do("POST", "/api/link", `{"key":"`+key+`"}`); res.StatusCode != 410 {
		t.Fatalf("second use = %d", res.StatusCode)
	}
}

func TestInviteJoinsWithAnAccount(t *testing.T) {
	o, srv := office(t)
	inv, why := o.Accounts.MakeInvite("Ada", "member", "Grace")
	if inv == nil {
		t.Fatal(why)
	}
	c := newClient(t, srv)
	if _, body := c.do("POST", "/api/join", `{"token":"`+inv.Token+`","peek":true}`); body != `{"name":"Grace","role":"member","by":"Ada","project":"the office"}` {
		t.Fatalf("peek = %s", body)
	}
	if res, body := c.do("POST", "/api/join", `{"token":"`+inv.Token+`","password":"a long password"}`); res.StatusCode != 200 {
		t.Fatalf("join = %d %s", res.StatusCode, body)
	}
	if _, body := c.do("GET", "/api/whoami", ""); body != `{"ok":true,"me":{"account":{"name":"Grace","role":"member"},"admin":false}}` {
		t.Fatalf("whoami = %s", body)
	}
	other := newClient(t, srv)
	if res, _ := other.do("POST", "/api/login", `{"name":"grace","password":"a long password"}`); res.StatusCode != 200 {
		t.Fatalf("account login = %d", res.StatusCode)
	}
}

func TestGuessesAreRateLimited(t *testing.T) {
	_, srv := office(t)
	c := newClient(t, srv)
	for i := 0; i < 10; i++ {
		c.do("POST", "/api/login", `{"password":"nope"}`)
	}
	if res, _ := c.do("POST", "/api/login", `{"password":"hunter2"}`); res.StatusCode != 429 {
		t.Fatalf("11th guess = %d", res.StatusCode)
	}
}

func TestModelsComeFromTheProvidersOwnCLI(t *testing.T) {
	bin := t.TempDir()
	// A grok that lists two models, and a codex that can't list any.
	if err := os.WriteFile(filepath.Join(bin, "grok"), []byte("#!/bin/sh\necho 'Available models:'\necho '  - grok-4.7'\necho '  * grok-4.6 (default)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho secret >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	_, srv := office(t)
	c := newClient(t, srv)
	if res, _ := c.do("GET", "/api/agents/grok/models", ""); res.StatusCode != 401 {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)
	if res, body := c.do("GET", "/api/agents/grok/models", ""); res.StatusCode != 200 || body != `{"models":[{"id":"grok-4.7"},{"id":"grok-4.6"}]}` {
		t.Fatalf("grok: %d %s", res.StatusCode, body)
	}
	if res, body := c.do("GET", "/api/agents/codex/models", ""); res.StatusCode != 502 || body != `{"error":"Could not load Codex models"}` {
		t.Fatalf("codex: %d %s", res.StatusCode, body)
	}
	for _, path := range []string{"/api/agents/claude/models", "/api/agents/nope/models", "/api/agents/grok/models/x", "/api/agents/grok"} {
		if res, body := c.do("GET", path, ""); res.StatusCode != 404 || body != `{"error":"Not found"}` {
			t.Errorf("%s: %d %s", path, res.StatusCode, body)
		}
	}
}
