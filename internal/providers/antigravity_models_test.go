package providers

import (
	"errors"
	"strings"
	"testing"
)

// What `agy models` 1.5.31 printed on a Mac with no terminal attached (2026-12-19), plus a row as a
// terminal shows it (spaces, not a TAB), a repeat and lines that aren't models.
const agyModels = "gemini-4-neon-high\tGemini Neon (High)\n" +
	"gemini-4-neon-xhigh\tGemini Neon (XHigh)\n" +
	"gemini-4-neon-medium\tGemini Neon (Medium)\n" +
	"gemini-4-neon-low\tGemini Neon (Low)\n" +
	"gemini-4-carbon-medium\tGemini Carbon (Medium)\n" +
	"gemini-4-carbon-high\tGemini Carbon (High)\n" +
	"gemini-4-carbon-low\tGemini Carbon (Low)\n" +
	"gemini-pro-orchestrator-neon\tOrchestrator (Neon)\n" +
	"gemini-pro-orchestrator\tOrchestrator (Carbon)\n" +
	"claude-opus-5-5-low\tClaude Opus 5.5 (Low)\n" +
	"claude-opus-5-5-medium\tClaude Opus 5.5 (Medium)\n" +
	"claude-opus-5-5-high\tClaude Opus 5.5 (High)\n" +
	"gemini-helium-high   Gemini Helium (High)\n" +
	"gemini-4-neon-high\tGemini Neon (High)\n" +
	"\n" +
	"bad\x01id\tNot a model id\n"

func TestAntigravityCatalogueGroupsEfforts(t *testing.T) {
	var call []string
	models, err := fetchAntigravity(func(_ string, args []string, _ string, _ int64) (string, error) {
		call = args
		return agyModels, nil
	}, "agy", "/p")
	want := `[{"id":"gemini-4-neon-high","name":"Gemini Neon","efforts":["low","medium","high","xhigh"],"note":"gemini-4-neon"},` +
		`{"id":"gemini-4-carbon-medium","name":"Gemini Carbon","efforts":["low","medium","high"],"note":"gemini-4-carbon"},` +
		`{"id":"gemini-pro-orchestrator-neon","name":"Orchestrator (Neon)"},{"id":"gemini-pro-orchestrator","name":"Orchestrator (Carbon)"},` +
		`{"id":"claude-opus-5-5-low","name":"Claude Opus 5.5","efforts":["low","medium","high"],"note":"claude-opus-5-5"},` +
		`{"id":"gemini-helium-high","name":"Gemini Helium","efforts":["high"],"note":"gemini-helium"}]`
	if err != nil || strings.Join(call, " ") != "models" || asJSON(t, models) != want {
		t.Fatal(asJSON(t, models), call, err)
	}
	_, err = fetchAntigravity(func(string, []string, string, int64) (string, error) {
		return "", errors.New("exit status 1")
	}, "agy", "/p")
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatal(err)
	}
}

func TestAntigravityModelTakesTheEffort(t *testing.T) {
	for _, c := range [][3]string{
		{"gemini-4-neon-high", "low", "gemini-4-neon-low"},
		{"gemini-4-neon-high", "xhigh", "gemini-4-neon-xhigh"},
		{"gemini-4-neon-high", "", "gemini-4-neon-high"},
		{"claude-opus-5-5-low", "high", "claude-opus-5-5-high"},
		{"gemini-pro-orchestrator", "high", "gemini-pro-orchestrator"},
		{"gemini-pro-orchestrator-neon", "low", "gemini-pro-orchestrator-neon"},
		{"gemini-4-neon-high", "none", "gemini-4-neon-high"},
	} {
		if got := AntigravityModel(c[0], c[1]); got != c[2] {
			t.Errorf("AntigravityModel(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
