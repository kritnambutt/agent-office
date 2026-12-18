package httpapi

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kritnambutt/hive-deck/internal/agentlogin"
)

// Settings › Sign-ins lists the CLIs, and only a same-origin POST for a one-click provider gets through.
func TestAgentLoginRoute(t *testing.T) {
	o, srv := office(t)
	o.Logins = agentlogin.New(agentlogin.Options{Command: func(string) string { return "" }})
	c := newClient(t, srv)
	if res, _ := c.do("GET", "/api/agents/login", ""); res.StatusCode != 401 {
		t.Fatalf("signed out = %d", res.StatusCode)
	}
	c.do("POST", "/api/link", `{"key":"`+strings.TrimPrefix(o.SignInLink(), "/login#key=")+`"}`)
	res, body := c.do("GET", "/api/agents/login", "")
	if res.StatusCode != 200 || !strings.Contains(body, `"oneClick":["claude","codex","antigravity","cursor"]`) || !strings.Contains(body, `"flows":[]`) {
		t.Fatalf("get = %d %s", res.StatusCode, body)
	}
	if res, _ := c.do("POST", "/api/agents/login/start", `{"provider":"codex"}`); res.StatusCode != 403 {
		t.Fatalf("post from another page = %d", res.StatusCode)
	}
	post := func(path, body string) (int, string) {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Origin", srv.URL)
		resp, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if code, _ := post("/api/agents/login/start", `{"provider":"opencode"}`); code != 400 {
		t.Fatalf("not one-click = %d", code)
	}
	if code, body := post("/api/agents/login/start", `{"provider":"codex"}`); code != 409 || !strings.Contains(body, "isn't installed") {
		t.Fatalf("no CLI = %d %s", code, body)
	}
	if code, _ := post("/api/agents/login/cancel", `{"provider":"codex"}`); code != 200 {
		t.Fatalf("cancel = %d", code)
	}
	if code, _ := post("/api/agents/login/nope", `{"provider":"codex"}`); code != 404 {
		t.Fatalf("unknown = %d", code)
	}
}
