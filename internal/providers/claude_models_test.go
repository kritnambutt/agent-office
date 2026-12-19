package providers

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestClaudeModelsFromInitialize(t *testing.T) {
	answer := strings.Join([]string{
		`{"type":"system","subtype":"init"}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"someone-else","response":{"models":[{"value":"opus"}]}}}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"hive-deck-models","response":{"models":[` +
			`{"value":"default","displayName":"Default (recommended)"},` +
			`{"value":"opus","displayName":"Opus 5.5","description":"For complex work","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},` +
			`{"value":"fable","displayName":"Fable 5.2","supportsEffort":true,"supportedEffortLevels":["low","high","turbo"]},` +
			`{"value":"claude-haiku-4-5-20251001","displayName":"Haiku 4.5","overflow":true},` +
			`{"value":"claude-opus-4-8","displayName":"Opus 4.8","overflow":true,"supportsEffort":true},` +
			`{"value":"rm -rf /","displayName":"bad"}]}}}`,
	}, "\n")
	var got []string
	run := func(file string, args []string, cwd string, max int64) (string, error) {
		got = append([]string{file, cwd}, args...)
		return answer, nil
	}
	models, err := fetchClaude(run, "claude", "/work")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, "stream-json") || !slices.Contains(got, "--strict-mcp-config") || got[0] != "claude" || got[1] != "/work" {
		t.Errorf("ran %q", got)
	}
	want := `[{"id":"opus","name":"Opus 5.5","efforts":["low","medium","high","xhigh","max"],"note":"For complex work"},` +
		`{"id":"fable","name":"Fable 5.2","efforts":["low","high"]},` +
		`{"id":"claude-haiku-4-5-20251001","name":"Haiku 4.5","efforts":[],"more":true},` +
		`{"id":"claude-opus-4-8","name":"Opus 4.8","more":true}]`
	if s := asJSON(t, models); s != want {
		t.Errorf("models\n got %s\nwant %s", s, want)
	}

	for _, out := range []string{"", "not json", `{"type":"control_response","response":{"subtype":"error","request_id":"hive-deck-models"}}`} {
		if _, err := fetchClaude(func(string, []string, string, int64) (string, error) { return out, nil }, "claude", ""); err == nil {
			t.Errorf("%q read as a list", out)
		}
	}
	if _, err := fetchClaude(func(string, []string, string, int64) (string, error) { return "", errors.New("no claude") }, "claude", ""); err == nil {
		t.Error("a CLI that failed read as a list")
	}
}
