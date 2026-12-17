package events

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/convert.json from what Convert does now")

// Every hook the workers' tests play (internal/workers/testdata/hooks.json, recorded off the Node
// office's own runs for each CLI) comes out as the events in testdata/convert.json.
func TestEachCLIsHooksBecomeTheLogsEvents(t *testing.T) {
	raw, err := os.ReadFile("../workers/testdata/hooks.json")
	if err != nil {
		t.Fatal(err)
	}
	var runs map[string]struct {
		Provider string `json:"provider"`
		Events   []struct {
			Event   string `json:"event"`
			Payload any    `json:"payload"`
		} `json:"events"`
	}
	if err := json.Unmarshal(raw, &runs); err != nil {
		t.Fatal(err)
	}
	got := map[string][]Event{}
	for name, run := range runs {
		for _, h := range run.Events {
			got[name] = append(got[name], Convert(run.Provider, h.Event, h.Payload)...)
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(got); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile("testdata/convert.json", b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/convert.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.Bytes(), want) {
		t.Fatalf("Convert differs from testdata/convert.json (go test -run HooksBecome -args -update to see how):\n%s", b.String())
	}
}

func TestToolCallsAreKeptShortAndWithoutSecrets(t *testing.T) {
	e := Convert("claude", "PreToolUse", map[string]any{
		"session_id": "s1", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "curl -H 'Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123' https://api.x.dev", "api_key": "k-123", "max_tokens": 10.0},
	})[0]
	if e.Kind != ToolStart || e.Tool != "Bash" || e.Session != "s1" {
		t.Fatalf("event %+v", e)
	}
	if string(e.Args) != `{"api_key":"[redacted]","command":"curl -H 'Authorization: [redacted]' https://api.x.dev","max_tokens":10}` {
		t.Fatalf("args %s", e.Args)
	}
	long := bytes.Repeat([]byte("é"), 3000)
	e = Convert("claude", "PostToolUseFailure", map[string]any{"tool_name": "Write", "tool_input": map[string]any{"content": string(long)}, "error": string(long)})[0]
	var cut string
	if json.Unmarshal(e.Args, &cut) != nil || len(cut) > MaxField || e.ArgsCut != len(`{"content":""}`)+len(long) {
		t.Fatalf("args cut to %d of %d", len(cut), e.ArgsCut)
	}
	if len(e.Text) != MaxField || e.TextCut != len(long) || *e.OK {
		t.Fatalf("text cut to %d of %d, ok %v", len(e.Text), e.TextCut, *e.OK)
	}
}

func TestAToolsAnswerIsWeighed(t *testing.T) {
	bash := Convert("claude", "PostToolUse", map[string]any{"tool_name": "Bash", "tool_response": map[string]any{"stdout": "12345", "stderr": "678", "interrupted": false}})[0]
	read := Convert("claude", "PostToolUse", map[string]any{"tool_name": "Read", "tool_response": map[string]any{"file": map[string]any{"content": "abc"}}})[0]
	none := Convert("claude", "PostToolUse", map[string]any{"tool_name": "Read"})[0]
	if bash.Out != 8 || read.Out < 20 || none.Out != 0 {
		t.Fatalf("%d %d %d", bash.Out, read.Out, none.Out)
	}
}
