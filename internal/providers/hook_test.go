package providers

import (
	"encoding/json"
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

// agy's hooks.json asks for PostInvocation too, and every event it posts names the transcript and
// the model (the Go office's own: the Node office leaves them out).
func TestAgyHookPostsItsTranscriptAndEveryModelCall(t *testing.T) {
	if !strings.Contains(string(mustJSON(t, AntigravityHookSpec())), `"PostInvocation":[{"type":"command"`) {
		t.Fatal("hooks.json has no PostInvocation")
	}
	var got struct{ uri, body string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		got.uri, got.body = r.URL.RequestURI(), string(data)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL, "AGENT_OFFICE_HOOK_TOKEN": "tok", "AGENT_OFFICE_WORKER_ID": "w-1"}
	var out strings.Builder
	RunHook([]string{"antigravity", "PostInvocation"}, strings.NewReader(`{"conversationId":"c1","invocationNum":3,"stepIdx":7,"transcriptPath":"/h/.gemini/antigravity-cli/brain/c1/.system_generated/logs/transcript.jsonl","modelName":"gemini-4-neon-high","lastUserInput":"secret plans"}`), &out, func(k string) string { return env[k] })
	if got.uri != "/hooks/antigravity?worker=w-1&event=PostInvocation" || out.String() != "{}" ||
		got.body != `{"conversationId":"c1","hookEventName":"PostInvocation","transcriptPath":"/h/.gemini/antigravity-cli/brain/c1/.system_generated/logs/transcript.jsonl","modelName":"gemini-4-neon-high","invocationNum":3}` {
		t.Fatalf("%+v %q", got, out.String())
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The office's answer to a PreToolUse is printed for the agent when it's a decision (the guard's);
// {} or a failed call leaves the agent's own answer as it was.
func TestHooksRelayTheGuardsDecision(t *testing.T) {
	answer, status := "", 200
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		posted = string(data)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL, "AGENT_OFFICE_HOOK_TOKEN": "tok", "AGENT_OFFICE_WORKER_ID": "w-1"}
	run := func(provider, event, stdin string) string {
		var out strings.Builder
		RunHook([]string{provider, event}, strings.NewReader(stdin), &out, func(k string) string { return env[k] })
		return out.String()
	}
	deny := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny"}}`
	codexCall := `{"session_id":"s1","tool_name":"shell","tool_use_id":"u1","tool_input":{"command":"rm -rf /"}}`
	agyCall := `{"conversationId":"c1","toolCall":{"id":"k","name":"run_command","args":{"CommandLine":"rm -rf /"}}}`
	for _, c := range []struct {
		provider, event, stdin, answer string
		status                         int
		want                           string
	}{
		{"codex", "PreToolUse", codexCall, deny, 200, deny},
		{"codex", "PreToolUse", codexCall, "{}", 200, "{}"},
		{"codex", "PreToolUse", codexCall, deny, 401, ""},
		{"codex", "PostToolUse", codexCall, deny, 200, "{}"},
		{"antigravity", "PreToolUse", agyCall, `{"decision":"deny"}`, 200, `{"decision":"deny"}`},
		{"antigravity", "PreToolUse", agyCall, "{}", 200, ""},
		{"antigravity", "PreToolUse", agyCall, "not json", 200, ""},
		{"claude", "PreToolUse", `{"session_id":"s1","tool_name":"Bash","tool_input":{"command":"rm -rf /"}}`, deny, 200, deny},
		{"claude", "PreToolUse", `{"session_id":"s1"}`, "{}", 200, ""},
		{"claude", "Stop", `{"session_id":"s1"}`, deny, 200, ""},
	} {
		answer, status = c.answer, c.status
		if got := run(c.provider, c.event, c.stdin); got != c.want {
			t.Errorf("%s %s answered %q: printed %q, want %q", c.provider, c.event, c.answer, got, c.want)
		}
	}
	// Codex's call goes with its arguments, for the guard's rules.
	answer, status = "{}", 200
	run("codex", "PreToolUse", codexCall)
	if !strings.Contains(posted, `"tool_input":{"command":"rm -rf /"}`) {
		t.Fatalf("posted %s", posted)
	}
}
