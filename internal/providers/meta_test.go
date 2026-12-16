package providers

import (
	"encoding/json"
	"testing"

	"github.com/kritnambutt/agent-office/internal/shared"
)

// The model checks give the same answers as the TypeScript ones, on every sample.
func TestModelChecksMatchTypeScript(t *testing.T) {
	var checks [][3]any
	if err := json.Unmarshal([]byte(shared.ModelChecks), &checks); err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		p, id, want := c[0].(string), c[1].(string), c[2].(bool)
		if got := TakesModel(p) && ValidModel(p, id); got != want {
			t.Errorf("%s %q: got %v, want %v", p, id, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	bad := "gpt 5"
	if got := ValidateModel("agent", "custom", &bad); got != "Models can only be selected for Claude Code, OpenCode, Codex, Antigravity, Grok, Muse, DeepSeek Harness, Pi, Cursor or Gemini CLI workers" {
		t.Fatal(got)
	}
	if got := ValidateModel("agent", "codex", &bad); got != "Invalid Codex model (expected a model id such as gpt-5.5, without whitespace)" {
		t.Fatal(got)
	}
	if got := ValidateEffort("agent", "cursor", "high"); got != "Reasoning effort can only be selected for Claude Code, OpenCode, Codex, Antigravity, Grok, Muse, DeepSeek Harness or Pi workers" {
		t.Fatal(got)
	}
	if ValidateEffort("agent", "claude", "high") != "" || ValidateModel("agent", "claude", nil) != "" {
		t.Fatal("rejected a good one")
	}
}
