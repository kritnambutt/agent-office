package httpapi

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/push"
)

func TestPushSubscribesFromTheOfficeOnly(t *testing.T) {
	o, srv := office(t)
	o.Push = push.Open(t.TempDir())
	c := newClient(t, srv)
	// A phone fetches the manifest and the service worker before anyone signs in.
	for path, ct := range map[string]string{"/manifest.webmanifest": "application/manifest+json", "/sw.js": "text/javascript; charset=utf-8"} {
		if res, _ := c.do("GET", path, ""); res.StatusCode != 200 || res.Header.Get("Content-Type") != ct {
			t.Errorf("GET %s = %d %q", path, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
	if res, _ := c.do("GET", "/api/push", ""); res.StatusCode != 401 {
		t.Fatalf("push key signed out = %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)
	if res, body := c.do("GET", "/api/push", ""); res.StatusCode != 200 || body != `{"key":"`+o.Push.Key()+`"}` {
		t.Fatalf("push key = %d %s", res.StatusCode, body)
	}
	sub := `{"endpoint":"https://example.com/steal","keys":{"p256dh":"x","auth":"y"}}`
	if res, _ := c.do("POST", "/api/push", sub); res.StatusCode != 403 {
		t.Fatalf("subscribe from another site = %d", res.StatusCode)
	}
	send := func(method, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+"/api/push", strings.NewReader(body))
		req.Header.Set("Origin", srv.URL)
		res, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := send("POST", sub); code != 400 || !strings.Contains(body, "push service") {
		t.Fatalf("subscribe to a non-push host = %d %s", code, body)
	}
	if code, _ := send("POST", "nonsense"); code != 400 {
		t.Fatalf("subscribe with nonsense = %d", code)
	}
	if code, body := send("DELETE", sub); code != 200 || body != `{"ok":true}` {
		t.Fatalf("unsubscribe = %d %s", code, body)
	}
}
