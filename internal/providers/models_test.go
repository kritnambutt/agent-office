package providers

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type modelCall struct {
	file, cwd string
	args      []string
	max       int64
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOpenCodeCatalogue(t *testing.T) {
	var calls []modelCall
	run := func(file string, args []string, cwd string, max int64) (string, error) {
		calls = append(calls, modelCall{file, cwd, args, max})
		// An OpenCode without --verbose: it's turned down, and the plain list is asked for.
		if strings.Contains(strings.Join(args, " "), "--verbose") {
			return "", errors.New("Unknown argument: verbose")
		}
		return "openai/gpt-5\nopenrouter/deepseek/deepseek-r1\nopenai/gpt-5\n", nil
	}
	models, err := fetchOpenCode(run, "/custom/opencode", "/project")
	if err != nil || asJSON(t, models) != `[{"id":"openai/gpt-5"},{"id":"openrouter/deepseek/deepseek-r1"}]` {
		t.Fatalf("%s %v", asJSON(t, models), err)
	}
	if len(calls) != 2 || calls[0].max != 16<<20 || calls[1].max != 1<<20 || calls[1].cwd != "/project" || strings.Join(calls[1].args, " ") != "models" {
		t.Fatalf("%+v", calls)
	}

	detail := func(v any) string { data, _ := json.MarshalIndent(v, "", "  "); return string(data) }
	stdout := strings.Join([]string{
		"opencode/big-pickle",
		detail(map[string]any{"id": "big-pickle", "name": "Big Pickle", "variants": map[string]any{}}),
		"amazon-bedrock/anthropic.claude-opus-5-5",
		detail(map[string]any{"name": "Claude Opus 5.5", "limit": map[string]any{"context": 200000}, "variants": map[string]any{"low": map[string]any{"a": 1}, "medium": map[string]any{}, "high": map[string]any{}, "max": map[string]any{}}}),
		"openai/gpt-5",
		detail(map[string]any{"name": "GPT-5", "variants": map[string]any{"minimal": map[string]any{}, "low": map[string]any{}, "medium": map[string]any{}, "high": map[string]any{}}}),
		"local/plain", "local/odd", "{ not json", "}",
		"local/unnamed",
		detail(map[string]any{"id": "unnamed", "name": "local/unnamed"}),
		"",
	}, "\n")
	models, err = fetchOpenCode(func(string, []string, string, int64) (string, error) { return stdout, nil }, "opencode", "/project")
	want := `[{"id":"opencode/big-pickle","name":"Big Pickle","efforts":[]},` +
		`{"id":"amazon-bedrock/anthropic.claude-opus-5-5","name":"Claude Opus 5.5","efforts":["low","medium","high","max"]},` +
		`{"id":"openai/gpt-5","name":"GPT-5","efforts":["low","medium","high"]},` +
		`{"id":"local/plain"},{"id":"local/odd"},{"id":"local/unnamed"}]`
	if err != nil || asJSON(t, models) != want {
		t.Fatalf("got  %s\nwant %s", asJSON(t, models), want)
	}

	_, err = fetchOpenCode(func(string, []string, string, int64) (string, error) { return "", errors.New("secret-token") }, "opencode", "/p")
	if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "unavailable") {
		t.Fatal(err)
	}
}

func TestCodexCatalogue(t *testing.T) {
	levels := func(efforts ...string) []any {
		var out []any
		for _, e := range efforts {
			out = append(out, map[string]any{"effort": e, "description": "x"})
		}
		return out
	}
	stdout, _ := json.Marshal(map[string]any{"models": []any{
		map[string]any{"slug": "gpt-6-astra", "display_name": "GPT-6-Astra", "visibility": "list", "supported_reasoning_levels": levels("low", "medium", "high", "xhigh", "max", "ultra")},
		map[string]any{"slug": "gpt-reserve", "display_name": "GPT-Reserve", "visibility": "hide", "supported_reasoning_levels": levels("low")},
		map[string]any{"slug": "gpt-5.5", "display_name": "GPT-5.5", "visibility": "list", "supported_reasoning_levels": levels("low", "medium", "high", "xhigh")},
		map[string]any{"slug": "bad slug", "display_name": "Nope", "visibility": "list"},
		map[string]any{"slug": "gpt-oss:20b", "display_name": "gpt-oss:20b"},
		map[string]any{"slug": "gpt-6-astra", "display_name": "Again", "visibility": "list"},
		"junk",
	}})
	var call modelCall
	models, err := fetchCodex(func(file string, args []string, cwd string, max int64) (string, error) {
		call = modelCall{file, cwd, args, max}
		return string(stdout), nil
	}, "/custom/codex", "/project")
	want := `[{"id":"gpt-6-astra","name":"GPT-6-Astra","efforts":["low","medium","high","xhigh","max"]},{"id":"gpt-5.5","name":"GPT-5.5","efforts":["low","medium","high","xhigh"]},{"id":"gpt-oss:20b"}]`
	if err != nil || asJSON(t, models) != want {
		t.Fatalf("got  %s\nwant %s", asJSON(t, models), want)
	}
	if call.file != "/custom/codex" || strings.Join(call.args, " ") != "debug models" || call.max != 16<<20 {
		t.Fatalf("%+v", call)
	}
	for _, bad := range []string{"error: unrecognized subcommand", `{"models":"none"}`} {
		if _, err := fetchCodex(func(string, []string, string, int64) (string, error) { return bad, nil }, "codex", "/p"); err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Fatal(bad, err)
		}
	}
}

func TestGrokAndCursorCatalogues(t *testing.T) {
	grok := "You are logged in with grok.com.\n\nDefault model: grok-4.6\n\nAvailable models:\n  - grok-4.7\n  * grok-4.6 (default)\n  - grok-4.5\n"
	models, err := fetchGrok(func(string, []string, string, int64) (string, error) { return grok, nil }, "grok", "/p")
	if err != nil || asJSON(t, models) != `[{"id":"grok-4.7"},{"id":"grok-4.6"},{"id":"grok-4.5"}]` {
		t.Fatal(asJSON(t, models), err)
	}
	cursor := strings.Join([]string{
		"\x1b[2mAvailable models\x1b[22m",
		"",
		"\x1b[36mauto\x1b[39m \x1b[2m- Auto\x1b[22m",
		"\x1b[32mcomposer-2.5\x1b[39m \x1b[2m- Composer 2.5\x1b[22m\x1b[2m (current, default)\x1b[22m",
		"gpt-5 - GPT-5",
		"sonnet-4-thinking",
		"gpt-5 - GPT-5",
		"bad/model - Not a Cursor id",
		"",
		"Tip: use --model <id> (or /model <id> in interactive mode) to switch. Parameterized models also accept quoted overrides, e.g. --model 'claude-opus-4-8[context=1m,effort=high,fast=false]'.",
	}, "\n")
	models, err = fetchCursor(func(string, []string, string, int64) (string, error) { return cursor, nil }, "cursor-agent", "/p")
	if err != nil || asJSON(t, models) != `[{"id":"auto","name":"Auto"},{"id":"composer-2.5","name":"Composer 2.5"},{"id":"gpt-5","name":"GPT-5"},{"id":"sonnet-4-thinking"}]` {
		t.Fatal(asJSON(t, models), err)
	}
	models, err = fetchCursor(func(string, []string, string, int64) (string, error) {
		return "No models available for this account.\n", nil
	}, "c", "/p")
	if err != nil || len(models) != 0 {
		t.Fatal(models, err)
	}
	_, err = fetchCursor(func(string, []string, string, int64) (string, error) {
		return "", errors.New("Authentication required")
	}, "c", "/p")
	if err == nil || strings.Contains(err.Error(), "Authentication") {
		t.Fatal(err)
	}
}

func TestEveryCatalogueProviderHasALister(t *testing.T) {
	for _, p := range Order {
		m, _ := MetaOf(p)
		if _, ok := listers[p]; ok != m.Catalog {
			t.Errorf("%s: lister %v, catalog %v", p, ok, m.Catalog)
		}
	}
}

func TestCatalogueCoalescesAndCaches(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	now := time.Unix(1000, 0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	fail := atomic.Bool{}
	c := newCatalogue(func() ([]ModelOption, error) {
		n := calls.Add(1)
		time.Sleep(5 * time.Millisecond)
		if fail.Load() {
			return nil, errors.New("gone")
		}
		return []ModelOption{{ID: "model-" + string(rune('0'+n))}}, nil
	}, clock)
	var wg sync.WaitGroup
	got := make([]string, 2)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := c.Get()
			if err != nil {
				t.Error(err)
			}
			got[i] = asJSON(t, m)
		}()
	}
	wg.Wait()
	if got[0] != `[{"id":"model-1"}]` || got[1] != got[0] || calls.Load() != 1 {
		t.Fatal(got, calls.Load())
	}
	advance(59999 * time.Millisecond)
	if m, _ := c.Get(); asJSON(t, m) != `[{"id":"model-1"}]` || calls.Load() != 1 {
		t.Fatal(m, calls.Load())
	}
	// Past its minute: the last list at once, and asked again for the next asker.
	advance(2 * time.Millisecond)
	if m, _ := c.Get(); asJSON(t, m) != `[{"id":"model-1"}]` {
		t.Fatal(m)
	}
	waitFor(t, func() bool { m, _ := c.Get(); return asJSON(t, m) == `[{"id":"model-2"}]` })
	// One that can't be listed any more leaves the last list standing.
	fail.Store(true)
	advance(61 * time.Second)
	for range 3 {
		if m, _ := c.Get(); asJSON(t, m) != `[{"id":"model-2"}]` {
			t.Fatal(m)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// One that never could says so.
	if _, err := newCatalogue(func() ([]ModelOption, error) { return nil, errors.New("gone") }, time.Now).Get(); err == nil {
		t.Fatal("no error")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestConfiguredAndCommand(t *testing.T) {
	for cmd, want := range map[string]string{"claude": "claude", "/usr/local/bin/codex": "codex", `C:\bin\Cursor-Agent.EXE`: "cursor", "agy": "antigravity", "my-agent": "custom"} {
		if got := Configured(cmd); got != want {
			t.Errorf("%s: %s, want %s", cmd, got, want)
		}
	}
	if Command("codex", "/opt/codex") != "/opt/codex" || Command("grok", "/opt/codex") != "grok" || Command("custom", "my-agent") != "my-agent" {
		t.Fatal("Command")
	}
}

// The answer `agy models` 1.5.31 gave on a Mac with no terminal attached (2026-12-19), cut short,
// plus a row as a terminal shows it (spaces, not a TAB).
func TestAntigravityCatalogue(t *testing.T) {
	agy := strings.Join([]string{
		"gemini-4-neon-high\tGemini Neon (High)",
		"gemini-4-neon-low\tGemini Neon (Low)",
		"gemini-pro-orchestrator\tOrchestrator (Carbon)",
		"claude-opus-5-5-high\tClaude Opus 5.5 (High)",
		"gemini-4-neon-high\tGemini Neon (High)",
		"",
		"bare-id",
		"gemini-helium-high   Gemini Helium (High)",
		"bad\x01id\tNot a model id",
	}, "\n")
	var call []string
	models, err := fetchAntigravity(func(_ string, args []string, _ string, _ int64) (string, error) {
		call = args
		return agy, nil
	}, "agy", "/p")
	want := `[{"id":"gemini-4-neon-high","name":"Gemini Neon (High)"},{"id":"gemini-4-neon-low","name":"Gemini Neon (Low)"},` +
		`{"id":"gemini-pro-orchestrator","name":"Orchestrator (Carbon)"},{"id":"claude-opus-5-5-high","name":"Claude Opus 5.5 (High)"},` +
		`{"id":"bare-id"},{"id":"gemini-helium-high","name":"Gemini Helium (High)"}]`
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
