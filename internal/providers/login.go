package providers

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/shared"
)

// Readiness is whether a provider can work on this machine: its CLI installed, signed in, and
// the route its requests take (a subscription, an API key, a cloud, a gateway).
type Readiness struct {
	Provider  string `json:"provider"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	// SignedIn is true or false when the CLI or its settings say; nil when the office can't tell,
	// which never stops a hire.
	SignedIn *bool  `json:"signedIn"`
	Route    string `json:"route,omitempty"`
	// Detail is the account or the credentials the route uses, as the CLI names them.
	Detail string `json:"detail,omitempty"`
	// SignInWith is the command that signs the CLI in, where it has one.
	SignInWith string `json:"signInWith,omitempty"`
	// OneClick is true when Settings › Sign-ins signs it in, through its own browser sign-in.
	OneClick bool `json:"oneClick,omitempty"`
}

// The routes a provider's requests can take.
const (
	RouteSubscription = "subscription"
	RouteAPIKey       = "api-key"
	RouteBedrock      = "bedrock"
	RouteVertex       = "vertex"
	RouteFoundry      = "foundry"
	RouteGateway      = "gateway"
	RouteGoogle       = "google"
)

// signInCommands are how each CLI is signed in, from a terminal.
var signInCommands = map[string]string{
	"claude":      "claude auth login",
	"codex":       "codex login",
	"cursor":      "cursor-agent login",
	"opencode":    "opencode auth login",
	"gemini":      "gemini",
	"antigravity": "agy login",
}

// OneClick are the providers Settings › Sign-ins signs in (internal/agentlogin): the message about one
// signed out points there instead of at a terminal.
var OneClick = map[string]bool{"claude": true, "codex": true, "antigravity": true, "cursor": true}

// StatusRunner runs a CLI and gives what it printed on stdout and stderr, whatever its exit code.
type StatusRunner func(file string, args []string, cwd string) (string, error)

// LoginStatusTimeout is how long a CLI gets to say whether it's signed in.
var LoginStatusTimeout = 10 * time.Second

func runStatus(file string, args []string, cwd string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), LoginStatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if len(out) > int(modelCommandMax) {
		out = out[:modelCommandMax]
	}
	// A CLI that says it's signed out often exits 1 doing it: what it printed still counts.
	if _, exited := err.(*exec.ExitError); exited {
		err = nil
	}
	return string(out), err
}

func yes() *bool { t := true; return &t }
func no() *bool  { f := false; return &f }

// loginProbe works out one provider's sign-in from its environment, its settings and its CLI.
type loginProbe func(run StatusRunner, command, cwd string, getenv func(string) string, home string) Readiness

var loginProbes = map[string]loginProbe{
	"claude":      claudeLogin,
	"codex":       codexLogin,
	"cursor":      cursorSignIn,
	"opencode":    openCodeLogin,
	"gemini":      geminiLogin,
	"antigravity": agyLogin,
	"grok":        envLogin("GROK_API_KEY", "XAI_API_KEY"),
	"dsh":         envLogin("DEEPSEEK_API_KEY"),
}

// envLogin is a provider whose key in the environment signs it in; without one the office can't tell.
func envLogin(keys ...string) loginProbe {
	return func(_ StatusRunner, _, _ string, getenv func(string) string, _ string) Readiness {
		for _, k := range keys {
			if getenv(k) != "" {
				return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: k}
			}
		}
		return Readiness{}
	}
}

// claudeEnv is Claude Code signed in by its environment: a key, a token, a cloud or a gateway.
func claudeEnv(getenv func(string) string) (Readiness, bool) {
	switch {
	case getenv("CLAUDE_CODE_USE_BEDROCK") != "":
		return Readiness{SignedIn: yes(), Route: RouteBedrock}, true
	case getenv("CLAUDE_CODE_USE_VERTEX") != "":
		return Readiness{SignedIn: yes(), Route: RouteVertex}, true
	case getenv("CLAUDE_CODE_USE_FOUNDRY") != "":
		return Readiness{SignedIn: yes(), Route: RouteFoundry}, true
	case getenv("ANTHROPIC_API_KEY") != "":
		return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: "ANTHROPIC_API_KEY"}, true
	case getenv("CLAUDE_CODE_OAUTH_TOKEN") != "":
		return Readiness{SignedIn: yes(), Route: RouteSubscription, Detail: "CLAUDE_CODE_OAUTH_TOKEN"}, true
	case getenv("ANTHROPIC_AUTH_TOKEN") != "":
		return Readiness{SignedIn: yes(), Route: RouteGateway, Detail: "ANTHROPIC_AUTH_TOKEN"}, true
	case getenv("ANTHROPIC_BASE_URL") != "":
		// Something in front of the API signs its requests: only it knows.
		return Readiness{Route: RouteGateway, Detail: "ANTHROPIC_BASE_URL"}, true
	}
	return Readiness{}, false
}

// claudeSettingsSignIn is Claude Code's settings.json signing it in: an apiKeyHelper, or a key in its env.
func claudeSettingsSignIn(dir string) (Readiness, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return Readiness{}, false
	}
	var s struct {
		APIKeyHelper string            `json:"apiKeyHelper"`
		Env          map[string]string `json:"env"`
	}
	if json.Unmarshal(b, &s) != nil {
		return Readiness{}, false
	}
	if s.APIKeyHelper != "" {
		return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: "apiKeyHelper"}, true
	}
	return claudeEnv(func(k string) string { return s.Env[k] })
}

// claudeLogin reads `claude auth status --json`, after the environment and the settings.
func claudeLogin(run StatusRunner, command, cwd string, getenv func(string) string, home string) Readiness {
	if r, ok := claudeEnv(getenv); ok {
		return r
	}
	dir := getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home, ".claude")
	}
	if r, ok := claudeSettingsSignIn(dir); ok {
		return r
	}
	out, err := run(command, []string{"auth", "status", "--json"}, cwd)
	if err != nil {
		return Readiness{}
	}
	return ClaudeAuthStatus(out)
}

// ClaudeAuthStatus reads what `claude auth status --json` printed.
func ClaudeAuthStatus(out string) Readiness {
	var s struct {
		LoggedIn     *bool  `json:"loggedIn"`
		AuthMethod   string `json:"authMethod"`
		APIProvider  string `json:"apiProvider"`
		Email        string `json:"email"`
		Organization string `json:"orgName"`
	}
	start := strings.Index(out, "{")
	if start < 0 || json.Unmarshal([]byte(out[start:]), &s) != nil || s.LoggedIn == nil {
		return Readiness{}
	}
	r := Readiness{SignedIn: s.LoggedIn}
	switch p := strings.ToLower(s.APIProvider); {
	case p != "" && p != "firstparty":
		// Bedrock, Vertex and the rest sign in their own way: logged out of claude.ai is fine.
		return Readiness{Route: p}
	}
	method := strings.ToLower(s.AuthMethod)
	switch {
	case !*s.LoggedIn:
	case strings.Contains(method, "claude.ai") || strings.Contains(method, "oauth") || strings.Contains(method, "subscription"):
		r.Route = RouteSubscription
	case strings.Contains(method, "key") || strings.Contains(method, "console"):
		r.Route = RouteAPIKey
	default:
		r.Route = s.AuthMethod
	}
	if *s.LoggedIn {
		r.Detail = s.Email
	}
	return r
}

// codexLogin reads `codex login status`, after the environment.
func codexLogin(run StatusRunner, command, cwd string, getenv func(string) string, _ string) Readiness {
	for _, k := range []string{"CODEX_API_KEY", "OPENAI_API_KEY"} {
		if getenv(k) != "" {
			return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: k}
		}
	}
	out, err := run(command, []string{"login", "status"}, cwd)
	if err != nil {
		return Readiness{}
	}
	return CodexLoginStatus(out)
}

// CodexLoginStatus reads what `codex login status` printed.
func CodexLoginStatus(out string) Readiness {
	text := strings.ToLower(plain(out))
	switch {
	case strings.Contains(text, "not logged in"):
		return Readiness{SignedIn: no()}
	case strings.Contains(text, "logged in using chatgpt"):
		return Readiness{SignedIn: yes(), Route: RouteSubscription, Detail: "ChatGPT"}
	case strings.Contains(text, "logged in using an api key"):
		return Readiness{SignedIn: yes(), Route: RouteAPIKey}
	case strings.Contains(text, "logged in"):
		return Readiness{SignedIn: yes()}
	}
	return Readiness{}
}

// cursorSignIn reads `cursor-agent status`, after the environment.
func cursorSignIn(run StatusRunner, command, cwd string, getenv func(string) string, _ string) Readiness {
	if getenv("CURSOR_API_KEY") != "" {
		return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: "CURSOR_API_KEY"}
	}
	out, err := run(command, []string{"status"}, cwd)
	if err != nil {
		return Readiness{}
	}
	return CursorStatus(out)
}

var cursorAs = regexp.MustCompile(`(?i)logged in as\s+(\S+)`)

// CursorStatus reads what `cursor-agent status` printed.
func CursorStatus(out string) Readiness {
	text := plain(out)
	switch lower := strings.ToLower(text); {
	case strings.Contains(lower, "not logged in") || strings.Contains(lower, "not authenticated"):
		return Readiness{SignedIn: no()}
	case strings.Contains(lower, "logged in"):
		r := Readiness{SignedIn: yes(), Route: RouteSubscription}
		if m := cursorAs.FindStringSubmatch(text); m != nil && utf16Len(m[1]) <= modelNameMax {
			r.Detail = m[1]
		}
		return r
	}
	return Readiness{}
}

// openCodeLogin reads `opencode auth list`: which providers it holds credentials for, from its
// own sign-ins and the environment. OpenCode has free models too, so none signed in can still work.
func openCodeLogin(run StatusRunner, command, cwd string, _ func(string) string, _ string) Readiness {
	out, err := run(command, []string{"auth", "list"}, cwd)
	if err != nil {
		return Readiness{}
	}
	return OpenCodeAuthList(out)
}

var openCodeEntry = regexp.MustCompile(`^[●•*]\s+(.+?)\s*$`)
var openCodeKind = regexp.MustCompile(`\s+(?:oauth|api|wellknown|[A-Z][A-Z0-9_]*_(?:KEY|TOKEN))$`)

// OpenCodeAuthList reads what `opencode auth list` printed.
func OpenCodeAuthList(out string) Readiness {
	var names []string
	for _, line := range lines(out) {
		line = strings.TrimLeft(strings.TrimSpace(line), "│┃|")
		m := openCodeEntry.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		name := strings.TrimSpace(openCodeKind.ReplaceAllString(m[1], ""))
		if name != "" && utf16Len(name) <= modelNameMax && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return Readiness{}
	}
	return Readiness{SignedIn: yes(), Route: RouteSubscription, Detail: strings.Join(names, ", ")}
}

// geminiLogin is Gemini CLI's and Antigravity's: a key or Vertex in the environment, or a Google
// sign-in kept in ~/.gemini.
func geminiLogin(_ StatusRunner, _, _ string, getenv func(string) string, home string) Readiness {
	switch {
	case getenv("GOOGLE_GENAI_USE_VERTEXAI") != "":
		return Readiness{SignedIn: yes(), Route: RouteVertex}
	case getenv("GEMINI_API_KEY") != "":
		return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: "GEMINI_API_KEY"}
	case getenv("GOOGLE_API_KEY") != "":
		return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: "GOOGLE_API_KEY"}
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "oauth_creds.json")); err == nil {
		return Readiness{SignedIn: yes(), Route: RouteGoogle}
	}
	return Readiness{}
}

// ExitRunner runs a CLI and gives its exit code and what it printed; err when it didn't run to an end.
type ExitRunner func(file string, args []string, cwd string) (int, string, error)

// runExit is the real ExitRunner.
var runExit ExitRunner = func(file string, args []string, cwd string) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), LoginStatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return -1, "", ctx.Err()
	}
	if e, ok := err.(*exec.ExitError); ok {
		return e.ExitCode(), string(out), nil
	}
	return 0, string(out), err
}

// agyUsage is an agy too old to know `login --status` saying so.
var agyUsage = regexp.MustCompile(`(?i)unknown|usage|invalid|flag|not a command`)

// agyLogin is Antigravity's CLI: a Gemini API key it's set up to use, else `agy login --status`,
// which exits 0 signed in and 1 signed out.
func agyLogin(_ StatusRunner, command, cwd string, getenv func(string) string, home string) Readiness {
	if getenv("GEMINI_API_KEY") != "" {
		if b, err := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")); err == nil {
			var s struct {
				ModelProvider string `json:"modelProvider"`
			}
			if json.Unmarshal(b, &s) == nil && s.ModelProvider == "gemini" {
				return Readiness{SignedIn: yes(), Route: RouteAPIKey, Detail: "GEMINI_API_KEY"}
			}
		}
	}
	if getenv("AGY_ADC_AUTH") != "" {
		return Readiness{Route: RouteGoogle, Detail: "AGY_ADC_AUTH"}
	}
	code, out, err := runExit(command, []string{"login", "--status"}, cwd)
	switch {
	case err != nil:
		return Readiness{}
	case code == 0:
		return Readiness{SignedIn: yes(), Route: RouteGoogle}
	case code == 1 && !agyUsage.MatchString(plain(out)):
		return Readiness{SignedIn: no()}
	}
	return Readiness{}
}

// Checker works out each provider's readiness, asking its CLI at most once a minute.
type Checker struct {
	command func(provider string) string
	cwd     string
	getenv  func(string) string
	home    string
	run     StatusRunner
	now     func() time.Time

	mu       sync.Mutex
	kept     map[string]checked
	checking map[string]bool
}

type checked struct {
	r  Readiness
	at time.Time
}

// NewChecker checks the CLIs command(provider) runs, in cwd, with this environment and home.
func NewChecker(command func(string) string, cwd string, getenv func(string) string, home string, run StatusRunner) *Checker {
	if run == nil {
		run = runStatus
	}
	return &Checker{command: command, cwd: cwd, getenv: getenv, home: home, run: run, now: time.Now, kept: map[string]checked{}, checking: map[string]bool{}}
}

// Check is provider's readiness now, or as it was within the last minute.
func (c *Checker) Check(provider string) Readiness {
	c.mu.Lock()
	k, ok := c.kept[provider]
	c.mu.Unlock()
	if ok && c.now().Sub(k.at) < modelCacheTTL {
		return k.r
	}
	r := Readiness{}
	command := c.command(provider)
	_, lookErr := exec.LookPath(command)
	installed := command != "" && lookErr == nil && provider != "custom"
	if probe := loginProbes[provider]; installed && probe != nil {
		r = probe(c.run, command, c.cwd, c.getenv, c.home)
	}
	r.Provider, r.Name, r.Installed, r.SignInWith, r.OneClick = provider, shared.ProviderNames[provider], installed, signInCommands[provider], OneClick[provider]
	c.mu.Lock()
	c.kept[provider] = checked{r, c.now()}
	c.mu.Unlock()
	return r
}

// Forget drops what provider's CLI last said, so the next Check asks it again: after it signed in or out.
func (c *Checker) Forget(provider string) {
	c.mu.Lock()
	delete(c.kept, provider)
	c.mu.Unlock()
}

// All is every provider's readiness but custom's, the CLIs asked side by side.
func (c *Checker) All() []Readiness {
	var ps []string
	for _, p := range Order {
		if p != "custom" {
			ps = append(ps, p)
		}
	}
	out := make([]Readiness, len(ps))
	var wg sync.WaitGroup
	for i, p := range ps {
		wg.Add(1)
		go func() { defer wg.Done(); out[i] = c.Check(p) }()
	}
	wg.Wait()
	return out
}

// Warm asks every CLI now, in the background, so the first hire has an answer to go by.
func (c *Checker) Warm() { go c.All() }

// SignedOut is why a hire with provider can't start because its CLI says it's signed out; "" when
// it's signed in or the office can't tell.
func (c *Checker) SignedOut(provider string) string {
	return signedOutWhy(c.Check(provider))
}

// Known is SignedOut from the last answer, however old, so a hire never waits on a CLI: an answer
// that's missing or past a minute is asked for again in the background, for the next hire.
func (c *Checker) Known(provider string) string {
	c.mu.Lock()
	k, ok := c.kept[provider]
	stale := !ok || c.now().Sub(k.at) >= modelCacheTTL
	if stale && !c.checking[provider] {
		c.checking[provider] = true
		go func() {
			c.Check(provider)
			c.mu.Lock()
			delete(c.checking, provider)
			c.mu.Unlock()
		}()
	}
	c.mu.Unlock()
	if !ok {
		return ""
	}
	return signedOutWhy(k.r)
}

func signedOutWhy(r Readiness) string {
	if !r.Installed || r.SignedIn == nil || *r.SignedIn {
		return ""
	}
	why := r.Name + " isn't signed in on this machine"
	if r.OneClick && r.SignInWith != "" {
		why += ": sign it in from Settings › Sign-ins, or run `" + r.SignInWith + "` in a terminal, first"
	} else if r.SignInWith != "" {
		why += ": run `" + r.SignInWith + "` in a terminal first"
	}
	return why + ", or hire with another CLI"
}
