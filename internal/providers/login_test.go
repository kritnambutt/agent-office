package providers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func signed(r Readiness) string {
	switch {
	case r.SignedIn == nil:
		return "?"
	case *r.SignedIn:
		return "yes"
	}
	return "no"
}

// Each CLI's own words about its sign-in, as it prints them.
func TestLoginStatusFixtures(t *testing.T) {
	cases := []struct {
		file          string
		read          func(string) Readiness
		signed, route string
		detail        string
	}{
		{"login/claude-signed-out.json", ClaudeAuthStatus, "no", "", ""},
		{"login/claude-subscription.json", ClaudeAuthStatus, "yes", RouteSubscription, "me@example.com"},
		{"login/claude-bedrock.json", ClaudeAuthStatus, "?", "bedrock", ""},
		{"login/codex-chatgpt.txt", CodexLoginStatus, "yes", RouteSubscription, "ChatGPT"},
		{"login/codex-api-key.txt", CodexLoginStatus, "yes", RouteAPIKey, ""},
		{"login/codex-signed-out.txt", CodexLoginStatus, "no", "", ""},
		{"login/cursor-signed-in.txt", CursorStatus, "yes", RouteSubscription, "me@example.com"},
		{"login/cursor-signed-out.txt", CursorStatus, "no", "", ""},
		{"login/opencode-auth-list.txt", OpenCodeAuthList, "yes", RouteSubscription, "Anthropic, GitHub Copilot, OpenAI"},
		{"login/opencode-none.txt", OpenCodeAuthList, "?", "", ""},
	}
	for _, c := range cases {
		r := c.read(fixture(t, c.file))
		if signed(r) != c.signed || r.Route != c.route || r.Detail != c.detail {
			t.Errorf("%s: signed %s route %q detail %q, want %s %q %q", c.file, signed(r), r.Route, r.Detail, c.signed, c.route, c.detail)
		}
	}
	for _, junk := range []string{"", "Error: unknown command 'auth'", "{not json"} {
		if r := ClaudeAuthStatus(junk); r.SignedIn != nil {
			t.Errorf("claude %q: %+v", junk, r)
		}
		if r := CodexLoginStatus(junk); r.SignedIn != nil {
			t.Errorf("codex %q: %+v", junk, r)
		}
	}
}

func TestPiCatalogue(t *testing.T) {
	out := fixture(t, "pi-list-models.txt")
	models, err := fetchPi(func(file string, args []string, _ string, _ int64) (string, error) {
		if file != "pi" || strings.Join(args, " ") != "--list-models" {
			t.Fatalf("ran %s %v", file, args)
		}
		return out, nil
	}, "pi", "/p")
	if err != nil || asJSON(t, models) != `[{"id":"anthropic/claude-sonnet-4-5"},{"id":"anthropic/claude-haiku-4-5"},{"id":"openai/gpt-4o-mini","efforts":[]}]` {
		t.Fatal(asJSON(t, models), err)
	}
	if _, err := fetchPi(func(string, []string, string, int64) (string, error) { return "No models.\n", nil }, "pi", "/p"); err == nil {
		t.Fatal("an empty list read as a catalogue")
	}
}

// The environment and the settings come before the CLI; a CLI that can't say leaves it open.
func TestChecker(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	for _, name := range []string{"claude", "codex", "opencode", "agy"} {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755)
	}
	home := filepath.Join(dir, "home")
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	outputs := map[string]string{
		"claude auth status --json": fixture(t, "login/claude-signed-out.json"),
		"codex login status":        fixture(t, "login/codex-signed-out.txt"),
	}
	var runs atomic.Int32
	run := func(file string, args []string, _ string) (string, error) {
		runs.Add(1)
		out, ok := outputs[filepath.Base(file)+" "+strings.Join(args, " ")]
		if !ok {
			return "", errors.New("no such command")
		}
		return out, nil
	}
	command := func(p string) string {
		if b := map[string]string{"claude": "claude", "codex": "codex", "opencode": "opencode", "antigravity": "agy", "cursor": "cursor-agent"}[p]; b != "" {
			return filepath.Join(bin, b)
		}
		return ""
	}
	fresh := func() *Checker { return NewChecker(command, dir, getenv, home, run) }

	c := fresh()
	if why := c.SignedOut("claude"); !strings.Contains(why, "Claude Code isn't signed in") || !strings.Contains(why, "Settings › Sign-ins") {
		t.Fatalf("claude: %q", why)
	}
	if why := c.SignedOut("codex"); !strings.Contains(why, "Settings › Sign-ins") || !strings.Contains(why, "codex login") {
		t.Fatalf("codex: %q", why)
	}
	// Asked again within the minute, the CLI isn't run again.
	n := runs.Load()
	c.SignedOut("claude")
	if runs.Load() != n {
		t.Fatal("asked the CLI again within a minute")
	}
	later := time.Now().Add(2 * time.Minute)
	c.now = func() time.Time { return later }
	c.SignedOut("claude")
	if runs.Load() == n {
		t.Fatal("kept an answer past a minute")
	}
	// Not installed, or nothing to go on: never stops a hire.
	if c.SignedOut("cursor") != "" || c.SignedOut("opencode") != "" || c.SignedOut("antigravity") != "" || c.SignedOut("pi") != "" {
		t.Fatal("stopped a hire it couldn't judge")
	}
	if r := c.Check("cursor"); r.Installed {
		t.Fatal("cursor-agent isn't there")
	}

	// A key, a cloud or a gateway in the environment signs Claude Code in.
	for k, route := range map[string]string{"ANTHROPIC_API_KEY": RouteAPIKey, "CLAUDE_CODE_USE_BEDROCK": RouteBedrock, "ANTHROPIC_BASE_URL": RouteGateway} {
		env = map[string]string{k: "1"}
		if r := fresh().Check("claude"); r.Route != route || fresh().SignedOut("claude") != "" {
			t.Errorf("%s: %+v", k, r)
		}
	}
	env = map[string]string{"OPENAI_API_KEY": "sk"}
	if r := fresh().Check("codex"); signed(r) != "yes" || r.Route != RouteAPIKey || r.Detail != "OPENAI_API_KEY" {
		t.Fatalf("codex key: %+v", r)
	}
	// So does an apiKeyHelper in its settings.
	env = map[string]string{}
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"apiKeyHelper":"~/bin/key"}`), 0o600)
	if r := fresh().Check("claude"); signed(r) != "yes" || r.Detail != "apiKeyHelper" {
		t.Fatalf("settings: %+v", r)
	}
	// A Google sign-in kept for Gemini CLI and Antigravity.
	os.MkdirAll(filepath.Join(home, ".gemini"), 0o755)
	os.WriteFile(filepath.Join(home, ".gemini", "oauth_creds.json"), []byte(`{}`), 0o600)
	if r := fresh().Check("antigravity"); signed(r) != "yes" || r.Route != RouteGoogle {
		t.Fatalf("antigravity: %+v", r)
	}
	if all := fresh().All(); len(all) != len(Order)-1 || all[0].Provider != "claude" || all[0].Name != "Claude Code" {
		t.Fatalf("all: %+v", all)
	}
}

// A hire goes by the last answer and never waits for the CLI.
func TestKnown(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\n"), 0o755)
	out := fixture(t, "login/claude-signed-out.json")
	asked := make(chan struct{}, 4)
	c := NewChecker(func(string) string { return filepath.Join(dir, "claude") }, dir, func(string) string { return "" }, dir, func(string, []string, string) (string, error) {
		asked <- struct{}{}
		return out, nil
	})
	if why := c.Known("claude"); why != "" {
		t.Fatalf("no answer yet, but %q", why)
	}
	<-asked
	deadline := time.Now().Add(5 * time.Second)
	for c.Known("claude") == "" {
		if time.Now().After(deadline) {
			t.Fatal("the background check never landed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPreamble(t *testing.T) {
	var none *Custom
	if none.Preamble() != "" || (&Custom{MCP: map[string]MCPServer{"x": {}}}).Preamble() != "" {
		t.Fatal("a preamble with nothing to say")
	}
	c := &Custom{Rules: "Answer in Thai.", SkillsDir: "/s", Skills: []SkillInfo{{"release", "Cut a release"}}}
	if p := c.Preamble(); p != "Rules for this session, from the office you work in:\n\nAnswer in Thai.\n\nSkills you can use are in /s: when a task fits one, read its SKILL.md first.\n- release: Cut a release\n" {
		t.Fatalf("%q", p)
	}
}

func TestAgyLogin(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	var code int
	var out string
	var err error
	was := runExit
	runExit = func(file string, args []string, _ string) (int, string, error) {
		if file != "agy" || strings.Join(args, " ") != "login --status" {
			t.Fatalf("ran %s %v", file, args)
		}
		return code, out, err
	}
	t.Cleanup(func() { runExit = was })

	for _, c := range []struct {
		code int
		out  string
		err  error
		want string
	}{
		{0, "", nil, "yes"},
		{1, "Not signed in", nil, "no"},
		// An agy that doesn't know --status can't say: a hire isn't stopped on that.
		{1, "error: unknown flag: --status", nil, "?"},
		{2, "", nil, "?"},
		{-1, "", errors.New("timed out"), "?"},
	} {
		code, out, err = c.code, c.out, c.err
		if got := signed(agyLogin(nil, "agy", "", getenv, home)); got != c.want {
			t.Errorf("exit %d %q: %s, want %s", c.code, c.out, got, c.want)
		}
	}

	// A Gemini API key counts only once agy is set up to use it.
	code, out, err = 1, "", nil
	env["GEMINI_API_KEY"] = "k"
	if got := signed(agyLogin(nil, "agy", "", getenv, home)); got != "no" {
		t.Errorf("a key on its own: %s", got)
	}
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"modelProvider":"gemini"}`), 0o644)
	if r := agyLogin(nil, "agy", "", getenv, home); signed(r) != "yes" || r.Route != RouteAPIKey {
		t.Errorf("with modelProvider gemini: %+v", r)
	}
}

func TestSignedOutPointsAtSettings(t *testing.T) {
	r := Readiness{Provider: "codex", Name: "Codex", Installed: true, SignedIn: no(), SignInWith: "codex login", OneClick: true}
	if why := signedOutWhy(r); !strings.Contains(why, "Settings › Sign-ins") {
		t.Errorf("codex: %q", why)
	}
	r = Readiness{Provider: "opencode", Name: "OpenCode", Installed: true, SignedIn: no(), SignInWith: "opencode auth login"}
	if why := signedOutWhy(r); !strings.Contains(why, "run `opencode auth login` in a terminal") {
		t.Errorf("opencode: %q", why)
	}
}
