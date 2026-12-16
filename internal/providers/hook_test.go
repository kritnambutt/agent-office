package providers

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClaudeHookPostsWhatClaudeSent(t *testing.T) {
	var got struct{ uri, auth, body string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		got.uri, got.auth, got.body = r.URL.RequestURI(), r.Header.Get("authorization"), string(data)
	}))
	defer srv.Close()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL, "AGENT_OFFICE_HOOK_TOKEN": "tok", "AGENT_OFFICE_WORKER_ID": "w 1"}
	var out strings.Builder
	RunHook([]string{"claude", "Stop"}, strings.NewReader(`{"session_id":"s","whatever":[1]}`), &out, func(k string) string { return env[k] })
	if got.uri != "/hooks/claude?worker=w+1&event=Stop" || got.auth != "Bearer tok" || got.body != `{"session_id":"s","whatever":[1]}` || out.String() != "" {
		t.Fatalf("%+v %q", got, out.String())
	}
	// Outside the office it does nothing.
	got.uri = ""
	RunHook([]string{"claude", "Stop"}, strings.NewReader(`{}`), &out, func(string) string { return "" })
	if got.uri != "" {
		t.Fatal("posted without an office")
	}
}

func TestClaudeHookWaitsForARestartingOffice(t *testing.T) {
	// A port nobody listens on, until the office is back a moment later.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	posted := make(chan string, 1)
	go func() {
		time.Sleep(1500 * time.Millisecond)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			posted <- "relisten: " + err.Error()
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, _ := io.ReadAll(r.Body)
			posted <- string(data)
		})}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
	}()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": "http://" + addr, "AGENT_OFFICE_HOOK_TOKEN": "tok", "AGENT_OFFICE_WORKER_ID": "w"}
	RunHook([]string{"claude", "Stop"}, strings.NewReader(`{"a":1}`), io.Discard, func(k string) string { return env[k] })
	select {
	case body := <-posted:
		if body != `{"a":1}` {
			t.Fatal(body)
		}
	case <-time.After(time.Second):
		t.Fatal("never posted")
	}
}
