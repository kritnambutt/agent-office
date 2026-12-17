package artifacts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPublishShareClear(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if _, err := s.Publish(Publish{Title: "x", Kind: HTML}); err == nil {
		t.Fatal("published an empty artifact")
	}
	if _, err := s.Publish(Publish{Title: "x", Kind: "pdf", Body: []byte("x")}); err == nil {
		t.Fatal("published a pdf")
	}
	a, err := s.Publish(Publish{Title: " Plan ", Kind: Markdown, Body: []byte("# Plan\n"), Floor: "f1", Worker: "w1", By: "Ada"})
	if err != nil || a.Version != 1 || a.Title != "Plan" || !validID(a.ID) {
		t.Fatalf("publish = %+v %v", a, err)
	}
	now = now.Add(time.Minute)
	b, err := s.Publish(Publish{ID: a.ID, Title: "Plan v2", Kind: HTML, Body: []byte("<p>2</p>")})
	if err != nil || b.ID != a.ID || b.Version != 2 || b.Created != a.Created || b.Updated == a.Updated {
		t.Fatalf("update = %+v %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, a.ID, "index.md")); !os.IsNotExist(err) {
		t.Fatal("the markdown file outlived the switch to HTML")
	}
	if _, err := s.Publish(Publish{ID: "0000000000", Title: "x", Kind: HTML, Body: []byte("x")}); err != ErrNotFound {
		t.Fatalf("replacing a missing one = %v", err)
	}
	// It comes back after a restart.
	s = Open(dir)
	s.now = func() time.Time { return now }
	if got, ok := s.Get(a.ID); !ok || got.Title != "Plan v2" {
		t.Fatalf("reopened = %+v", got)
	}
	if body, _ := s.Content(a.ID); string(body) != "<p>2</p>" {
		t.Fatalf("content = %q", body)
	}
	shared, _ := s.Share(a.ID, true)
	if len(shared.Public) < 20 {
		t.Fatalf("token %q", shared.Public)
	}
	if again, _ := s.Share(a.ID, true); again.Public != shared.Public {
		t.Fatal("sharing again changed the link")
	}
	if got, ok := s.ByToken(shared.Public); !ok || got.ID != a.ID {
		t.Fatal("token not found")
	}
	s.Share(a.ID, false)
	if _, ok := s.ByToken(shared.Public); ok {
		t.Fatal("old link works after making it private")
	}
	// Stale: private and unopened for 90 days. A public one stays.
	old, _ := s.Publish(Publish{Title: "Old", Kind: HTML, Body: []byte("x")})
	pub, _ := s.Publish(Publish{Title: "Pub", Kind: HTML, Body: []byte("x")})
	s.Share(pub.ID, true)
	now = now.Add(Stale + time.Hour)
	s.Opened(a.ID)
	if got := s.Clear(); len(got) != 1 || got[0] != old.ID {
		t.Fatalf("cleared %v, want only %s", got, old.ID)
	}
	if len(s.List()) != 2 {
		t.Fatalf("left %d", len(s.List()))
	}
	if s.Delete(a.ID) != nil || s.Delete(a.ID) != ErrNotFound {
		t.Fatal("delete")
	}
}

func TestServeIsSandboxed(t *testing.T) {
	rec := httptest.NewRecorder()
	Serve(rec, Artifact{Title: "Plan / 1", Kind: Markdown}, []byte("# Hi\n\n<script>alert(1)</script>\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"), true, true)
	h := rec.Header()
	if csp := h.Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "frame-ancestors 'self'") {
		t.Fatalf("csp %q", csp)
	}
	if d := h.Get("Content-Disposition"); !strings.Contains(d, `filename="Plan 1.html"`) {
		t.Fatalf("disposition %q", d)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<h1 id=\"hi\">Hi</h1>") || !strings.Contains(body, "<table>") || strings.Contains(body, "<script>alert") {
		t.Fatalf("document:\n%s", body)
	}
}

func TestServePublic(t *testing.T) {
	s := Open(t.TempDir())
	a, _ := s.Publish(Publish{Title: "Game", Kind: HTML, Body: []byte("<canvas></canvas>")})
	a, _ = s.Share(a.ID, true)
	srv := httptest.NewServer(ServePublic(s))
	defer srv.Close()
	get := func(path string) (int, string, http.Header) {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b), res.Header
	}
	if code, body, h := get("/p/" + a.Public); code != 200 || body != "<canvas></canvas>" || strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors") {
		t.Fatalf("public = %d %q %v", code, body, h)
	}
	for _, p := range []string{"/p/nope-nope-nope-nope-nope", "/a/" + a.ID, "/api/artifacts", "/"} {
		if code, _, _ := get(p); code != 404 {
			t.Fatalf("%s = %d", p, code)
		}
	}
}

func TestFunnel(t *testing.T) {
	status := `{"TCP":{"8443":{"HTTPS":true}},"Web":{"mac.tail1.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:4711"}}}},"AllowFunnel":{"mac.tail1.ts.net:8443":true}}`
	var ran [][]string
	on := false
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		ran = append(ran, args)
		switch {
		case args[0] == "funnel" && args[1] == "status":
			if on {
				return []byte(status), nil
			}
			return []byte(`{}`), nil
		case args[len(args)-1] == "off":
			on = false
		default:
			on = true
		}
		return nil, nil
	}
	f := &Funnel{port: 4711, run: run, cli: "tailscale", state: FunnelState{Available: true}}
	if st := f.Set(true); !st.On || st.URL != "https://mac.tail1.ts.net:8443" || st.Error != "" {
		t.Fatalf("on = %+v", st)
	}
	if got := strings.Join(ran[0], " "); got != "funnel --bg --yes --https=8443 http://127.0.0.1:4711" {
		t.Fatalf("ran %q", got)
	}
	if st := f.Set(false); st.On || st.URL != "" {
		t.Fatalf("off = %+v", st)
	}
	// Pointing at another port isn't ours.
	if _, ok := funnelURL([]byte(status), 9999); ok {
		t.Fatal("another port counted as ours")
	}
	// Funnel not allowed on the tailnet: hand back the page to allow it.
	f2 := &Funnel{port: 4711, cli: "tailscale", state: FunnelState{Available: true}, run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "status" {
			return []byte(`{}`), nil
		}
		return []byte("Funnel is not enabled on your tailnet.\nTo enable, visit:\n\n         https://login.tailscale.com/f/funnel?node=abc\n"), context.DeadlineExceeded
	}}
	if st := f2.Set(true); st.On || st.EnableURL != "https://login.tailscale.com/f/funnel?node=abc" || st.Error == "" {
		t.Fatalf("not allowed = %+v", st)
	}
}

func TestCommand(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.URL.Query().Get("worker") != "w1" {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method == "POST":
			json.NewDecoder(r.Body).Decode(&got)
			json.NewEncoder(w).Encode(map[string]any{"artifact": Artifact{ID: "abcdef0123", Title: got["title"], Version: 1}, "url": "http://localhost:4600/a/abcdef0123"})
		case r.URL.Path == "/office/artifacts/abcdef0123":
			w.Write([]byte("<p>hi</p>"))
		default:
			json.NewEncoder(w).Encode(map[string]any{"items": []Artifact{{ID: "abcdef0123", Title: "Plan", Kind: HTML, By: "Ada", Updated: 1}}})
		}
	}))
	defer srv.Close()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL + "/", "AGENT_OFFICE_WORKER_ID": "w1", "AGENT_OFFICE_HOOK_TOKEN": "tok"}
	file := filepath.Join(t.TempDir(), "plan.html")
	os.WriteFile(file, []byte("<html><title>The &amp; plan</title><p>x</p>"), 0o600)
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := Main(Command{Args: args, Stdin: strings.NewReader("# From stdin\n"), Stdout: &out, Stderr: &errb, Getenv: func(k string) string { return env[k] }})
		return code, out.String(), errb.String()
	}
	if code, out, _ := run("publish", file); code != 0 || got["title"] != "The & plan" || got["kind"] != "html" || !strings.Contains(out, "http://localhost:4600/a/abcdef0123") {
		t.Fatalf("publish = %d %q %v", code, out, got)
	}
	if code, _, _ := run("publish", "--id", "abcdef0123", "-", "--kind", "md"); code != 0 || got["id"] != "abcdef0123" || got["kind"] != "markdown" || got["title"] != "From stdin" {
		t.Fatalf("publish stdin = %d %v", code, got)
	}
	if code, out, _ := run("list"); code != 0 || !strings.Contains(out, "abcdef0123  Plan") {
		t.Fatalf("list = %d %q", code, out)
	}
	if code, out, _ := run("get", "abcdef0123"); code != 0 || out != "<p>hi</p>" {
		t.Fatalf("get = %d %q", code, out)
	}
	env = map[string]string{}
	if code, _, errs := run("list"); code != 1 || !strings.Contains(errs, "only works inside Hive Deck") {
		t.Fatalf("outside = %d %q", code, errs)
	}
}
