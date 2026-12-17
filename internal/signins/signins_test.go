package signins

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// A claude that's signed in once its folder has a file "in", and signs in with the code goodcode123.
const fakeClaude = `#!/bin/sh
case "$1 $2" in
"auth status")
  if [ -f "$CLAUDE_CONFIG_DIR/in" ]; then echo '{"loggedIn":true,"email":"ada@example.com","subscriptionType":"max"}'; else echo '{"loggedIn":false}'; exit 1; fi;;
"auth login")
  echo "Opening browser to sign in…"
  echo "If the browser didn't open, visit: https://claude.ai/oauth/authorize?code=true&client_id=x"
  printf "Paste code here if prompted > "
  while read code; do
    if [ "$code" = "goodcode123" ]; then touch "$CLAUDE_CONFIG_DIR/in"; echo "Login successful."; exit 0; fi
    echo "OAuth error: Invalid code"
    printf "Paste code here if prompted > "
  done
  exit 1;;
"auth logout") rm -f "$CLAUDE_CONFIG_DIR/in";;
esac
`

// A gh that's signed in once its folder has hosts.yml; the web sign-in waits for a file "approve".
const fakeGh = `#!/bin/sh
case "$1 $2" in
"api user")
  if [ -f "$GH_CONFIG_DIR/hosts.yml" ]; then echo '{"login":"octo","id":5,"name":"Octo Cat"}'; else echo "To get started with GitHub CLI, please run:  gh auth login" >&2; exit 4; fi;;
"auth login")
  case " $* " in
  *" --with-token "*)
    read t
    [ "$t" = "ghp_aaaaaaaaaaaaaaaaaaaaaaaa" ] || { echo "error validating token: HTTP 401: Bad credentials" >&2; exit 1; }
    echo ok > "$GH_CONFIG_DIR/hosts.yml";;
  *)
    echo "! First copy your one-time code: ABCD-1234" >&2
    echo "Open this URL to continue in your web browser: https://github.com/login/device" >&2
    while [ ! -f "$GH_CONFIG_DIR/approve" ]; do sleep 0.05; done
    echo ok > "$GH_CONFIG_DIR/hosts.yml";;
  esac;;
"auth logout") rm -f "$GH_CONFIG_DIR/hosts.yml";;
esac
`

const ada = "ada123"

type fixture struct {
	*SignIns
	dir     string
	admins  map[string]bool
	mu      sync.Mutex
	changes int
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"claude": fakeClaude, "gh": fakeGh} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{dir: dir, admins: map[string]bool{}}
	f.SignIns = New(Options{
		DataDir: filepath.Join(dir, ".agent-office"),
		Claude:  filepath.Join(bin, "claude"),
		Gh:      filepath.Join(bin, "gh"),
		Base: func() map[string]string {
			return map[string]string{"PATH": os.Getenv("PATH"), "HOME": dir, "GH_TOKEN": "office", "CLAUDE_CODE_OAUTH_TOKEN": "office"}
		},
		MayUseOffice: func(id string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.admins[id] },
		OnChange:     func(string) { f.mu.Lock(); f.changes++; f.mu.Unlock() },
	})
	t.Cleanup(func() { f.Shutdown(); f.Wait() })
	return f
}

func (f *fixture) setAdmin(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.admins[ada] = on
}

func (f *fixture) home(parts ...string) string {
	return filepath.Join(append([]string{f.dir, ".agent-office", "homes", ada}, parts...)...)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAnAccountRunsOnItsOwnFolders(t *testing.T) {
	f := setup(t)
	env := f.Apply(ada, f.o.Base(), nil, "")
	if env["GH_TOKEN"] != "" || env["CLAUDE_CODE_OAUTH_TOKEN"] != "" {
		t.Fatalf("the office's credentials leaked: %v", env)
	}
	if env["CLAUDE_CONFIG_DIR"] != f.home("claude") || env["GH_CONFIG_DIR"] != f.home("gh") || env["GIT_CONFIG_GLOBAL"] != f.home("gitconfig") {
		t.Fatalf("env = %v", env)
	}
	git, _ := os.ReadFile(f.home("gitconfig"))
	if !strings.Contains(string(git), "[credential \"https://github.com\"]\n\thelper =\n\thelper = \"!'"+f.o.Gh+"' auth git-credential\"") {
		t.Fatalf("gitconfig:\n%s", git)
	}
	if raw, _ := os.ReadFile(f.home("claude", ".claude.json")); !strings.Contains(string(raw), `"hasCompletedOnboarding": true`) {
		t.Fatalf(".claude.json: %s", raw)
	}
	// Only GitHub, for what the office does on GitHub as them.
	only := f.Apply(ada, f.o.Base(), nil, GitHub)
	if only["CLAUDE_CODE_OAUTH_TOKEN"] != "office" || only["GH_TOKEN"] != "" {
		t.Fatalf("only github: %v", only)
	}
}

func TestLookingFindsWhoTheyAre(t *testing.T) {
	f := setup(t)
	if f.ClaudeReady(ada) || f.GithubReady(ada) {
		t.Fatal("ready before signing in")
	}
	if _, why := f.GhAs(ada); why != Why(GitHub) {
		t.Fatalf("GhAs before signing in: %q", why)
	}
	f.Look(ada, true)
	s := f.State(ada)
	if s.Claude.Status != "none" || s.Claude.Error != nil || s.Github.Status != "none" || s.Github.Error != nil || s.Claude.How != HowLogin {
		t.Fatalf("signed out: %+v", s)
	}
	_ = os.WriteFile(f.home("claude", "in"), nil, 0o600)
	_ = os.WriteFile(f.home("gh", "hosts.yml"), []byte("ok"), 0o600)
	f.Look(ada, false) // just looked: nothing new
	if f.State(ada).Claude.Status != "none" {
		t.Fatal("looked again within the gap")
	}
	f.Look(ada, true)
	s = f.State(ada)
	if s.Claude.Who == nil || *s.Claude.Who != "ada@example.com · Max" || s.Github.Who == nil || *s.Github.Who != "@octo" {
		t.Fatalf("signed in: %+v %+v", s.Claude, s.Github)
	}
	if !f.ClaudeReady(ada) || !f.GithubReady(ada) || f.GithubLogin(ada) != "octo" {
		t.Fatal("not ready once signed in")
	}
	git, _ := os.ReadFile(f.home("gitconfig"))
	if !strings.Contains(string(git), "[user]\n\tname = \"Octo Cat\"\n\temail = \"5+octo@users.noreply.github.com\"\n") {
		t.Fatalf("gitconfig:\n%s", git)
	}
	env, why := f.GhAs(ada)
	if why != "" || !strings.Contains(strings.Join(env, "\n"), "GH_CONFIG_DIR="+f.home("gh")) {
		t.Fatalf("GhAs: %v %q", env, why)
	}
	// A new office remembers who they were.
	again := New(f.o)
	if !again.ClaudeReady(ada) || *again.State(ada).Github.Who != "@octo" {
		t.Fatal("not remembered")
	}
	f.SignOut(ada, GitHub)
	if f.GithubReady(ada) || f.State(ada).Github.Status != "none" {
		t.Fatalf("signed out of GitHub: %+v", f.State(ada).Github)
	}
	if git, _ := os.ReadFile(f.home("gitconfig")); strings.Contains(string(git), "[user]") {
		t.Fatal("their name stayed on commits")
	}
}

func TestSigningInToClaudeFromTheOffice(t *testing.T) {
	f := setup(t)
	if why := f.Code(ada, "goodcode123"); why != "Start signing in to Claude first" {
		t.Fatalf("code before start: %q", why)
	}
	if why := f.Start(ada, Claude); why != "" {
		t.Fatal(why)
	}
	waitFor(t, "the sign-in page", func() bool { p := f.State(ada).Claude.Pending; return p != nil && p.Url != nil })
	if u := *f.State(ada).Claude.Pending.Url; u != "https://claude.ai/oauth/authorize?code=true&client_id=x" {
		t.Fatalf("url %q", u)
	}
	if why := f.Code(ada, "nope"); why != "That doesn't look like the code from Claude's sign-in page" {
		t.Fatalf("short code: %q", why)
	}
	if why := f.Code(ada, "wrongcode99"); why != "" {
		t.Fatal(why)
	}
	waitFor(t, "the wrong code to be said", func() bool { e := f.State(ada).Claude.Error; return e != nil })
	if e := *f.State(ada).Claude.Error; e != "OAuth error: Invalid code" {
		t.Fatalf("error %q", e)
	}
	if why := f.Code(ada, " goodcode123 "); why != "" {
		t.Fatal(why)
	}
	waitFor(t, "signed in", func() bool { w := f.State(ada).Claude.Who; return w != nil })
	if s := f.State(ada).Claude; s.Status != "ok" || *s.Who != "ada@example.com · Max" || s.How != HowLogin {
		t.Fatalf("%+v", s)
	}
}

func TestSigningInToGitHubFromTheOffice(t *testing.T) {
	f := setup(t)
	if why := f.Start(ada, GitHub); why != "" {
		t.Fatal(why)
	}
	waitFor(t, "the one-time code", func() bool { p := f.State(ada).Github.Pending; return p != nil && p.Code != nil })
	p := f.State(ada).Github.Pending
	if *p.Code != "ABCD-1234" || *p.Url != "https://github.com/login/device" {
		t.Fatalf("%+v", p)
	}
	// Cancelled, it's back to none.
	f.Cancel(ada, GitHub)
	if s := f.State(ada).Github; s.Status != "none" || s.Pending != nil {
		t.Fatalf("cancelled: %+v", s)
	}
	if why := f.Start(ada, GitHub); why != "" {
		t.Fatal(why)
	}
	waitFor(t, "the one-time code", func() bool { p := f.State(ada).Github.Pending; return p != nil && p.Code != nil })
	_ = os.WriteFile(f.home("gh", "approve"), nil, 0o600)
	waitFor(t, "signed in", func() bool { return f.GithubReady(ada) })
	if s := f.State(ada).Github; *s.Who != "@octo" {
		t.Fatalf("%+v", s)
	}
}

func TestPastedTokens(t *testing.T) {
	f := setup(t)
	if why := f.Token(ada, Claude, "hello"); !strings.HasPrefix(why, "That isn't a token from `claude setup-token`") {
		t.Fatalf("%q", why)
	}
	oauth := "sk-ant-oat01-" + strings.Repeat("a", 30)
	if why := f.Token(ada, Claude, oauth+"\n"); why != "" {
		t.Fatal(why)
	}
	s := f.State(ada).Claude
	if s.How != HowToken || s.Who == nil || *s.Who != "a token from claude setup-token" || !f.ClaudeReady(ada) {
		t.Fatalf("%+v", s)
	}
	if env := f.Apply(ada, map[string]string{}, nil, Claude); env["CLAUDE_CODE_OAUTH_TOKEN"] != oauth || env["ANTHROPIC_API_KEY"] != "" {
		t.Fatalf("%v", env)
	}
	key := "sk-ant-api03-" + strings.Repeat("b", 30)
	_ = f.Token(ada, Claude, key)
	if env := f.Apply(ada, map[string]string{}, nil, Claude); env["ANTHROPIC_API_KEY"] != key {
		t.Fatalf("%v", env)
	}
	if raw, _ := os.ReadFile(f.home("claude", ".claude.json")); !strings.Contains(string(raw), key[len(key)-20:]) {
		t.Fatalf("API key not approved: %s", raw)
	}
	if why := f.Token(ada, GitHub, "x"); why != "That doesn't look like a GitHub token (ghp_…, github_pat_…)" {
		t.Fatalf("%q", why)
	}
	if why := f.Token(ada, GitHub, "ghp_bbbbbbbbbbbbbbbbbbbbbbbb"); why != "GitHub didn't take that token: error validating token: HTTP 401: Bad credentials" {
		t.Fatalf("%q", why)
	}
	if why := f.Token(ada, GitHub, "ghp_aaaaaaaaaaaaaaaaaaaaaaaa"); why != "" || !f.GithubReady(ada) {
		t.Fatalf("%q", why)
	}
}

func TestOnlyAdminsUseTheOfficesOwn(t *testing.T) {
	f := setup(t)
	if why := f.UseOffice(ada, Claude); why != "Only admins can use the office's own sign-ins" {
		t.Fatalf("%q", why)
	}
	f.setAdmin(true)
	if why := f.UseOffice(ada, Claude); why != "" {
		t.Fatal(why)
	}
	if s := f.State(ada); s.Claude.How != HowOffice || !s.Office || !f.ClaudeReady(ada) {
		t.Fatalf("%+v", s)
	}
	if env := f.Apply(ada, f.o.Base(), nil, ""); env["CLAUDE_CODE_OAUTH_TOKEN"] != "office" {
		t.Fatal("an admin on the office's own Claude lost it")
	}
	// Demoted: back on their own.
	f.setAdmin(false)
	if s := f.State(ada); s.Claude.How != HowLogin || f.ClaudeReady(ada) {
		t.Fatalf("%+v", s)
	}
}

func TestAGoneAccountsFolderGoes(t *testing.T) {
	f := setup(t)
	f.Apply(ada, map[string]string{}, nil, "")
	f.Apply("bob456", map[string]string{}, nil, "")
	f.Prune(map[string]bool{"bob456": true})
	waitFor(t, "the folder to go", func() bool { _, err := os.Stat(f.home()); return os.IsNotExist(err) })
	if _, err := os.Stat(filepath.Join(f.dir, ".agent-office", "homes", "bob456")); err != nil {
		t.Fatal("an account still there lost its folder")
	}
}

func TestLastWords(t *testing.T) {
	got := lastWords("\x1b[31mfirst\x1b[0m\r\nvisit https://x.y/z\r\n  the end  \r\nPaste code here > ")
	if got != "the end" {
		t.Fatalf("%q", got)
	}
}
