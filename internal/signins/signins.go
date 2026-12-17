// Package signins is everyone's own Claude and GitHub (src/server/signins.ts).
//
// In an office with accounts, each person's workers run on that person's own Claude plan and
// GitHub account. Every account gets a folder, .agent-office/homes/<id>/, holding its own Claude
// config (CLAUDE_CONFIG_DIR), gh config (GH_CONFIG_DIR) and git config (GIT_CONFIG_GLOBAL), and
// whatever runs for that account gets those in its environment in place of the office's: its
// workers, and what the office does on GitHub when they click (comment, merge, open a PR). Nothing
// global changes, so any number of people can be signed in to different accounts at once.
//
// Signing in happens from the office: it runs `claude auth login` or `gh auth login --web` against
// the account's folders and hands the browser the page to open (and GitHub's one-time code). A
// token from `claude setup-token`, or a GitHub token, can be pasted instead. Admins may keep using
// the office machine's own sign-ins.
//
// An office without accounts (you alone, on the shared password) never comes here: everything runs
// on the machine's own `claude` and `gh`.
package signins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/pty"
)

// Credentials the office's own environment may carry. None of them reach anything run as someone else.
var (
	claudeVars = []string{"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CONFIG_DIR", "CLAUDE_SECURESTORAGE_CONFIG_DIR"}
	githubVars = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_CONFIG_DIR", "GIT_CONFIG_GLOBAL"}
)

const (
	// GitHub's one-time codes last 15 minutes; a Claude sign-in link gets as long.
	flowTime = 15 * time.Minute
	// Someone's sign-ins are looked at again at most this often, unless they ask.
	lookGap     = 20 * time.Second
	lookTimeout = 30 * time.Second
	helpWhere   = "☰ → 🔐 Your sign-ins"
)

var (
	// From `claude setup-token` (sk-ant-oat01-…), or an Anthropic API key (sk-ant-api03-…).
	claudeToken = regexp.MustCompile(`^sk-ant-[a-z]+\d*-[A-Za-z0-9_-]{20,}$`)
	apiKey      = regexp.MustCompile(`^sk-ant-api`)
	// ghp_…, github_pat_…, gho_… and the like.
	githubToken = regexp.MustCompile(`^[A-Za-z0-9_]{20,255}$`)
	accountID   = regexp.MustCompile(`^[A-Za-z0-9]{6,64}$`)
	codeChars   = regexp.MustCompile(`^[A-Za-z0-9#_.~-]+$`)
	claudeURL   = regexp.MustCompile(`https://\S*oauth/authorize\?\S+`)
	complaint   = regexp.MustCompile(`(?i)error|invalid|expired|failed`)
	ghCode      = regexp.MustCompile(`(?i)one-time code:\s*([A-Z0-9]{4}-[A-Z0-9]{4})`)
	ghDevice    = regexp.MustCompile(`https://github\.com/login/device\S*`)
	ghSignedOut = regexp.MustCompile(`(?i)auth login|not logged in|authenticat|401|bad credentials`)
)

// Kinds of sign-in.
const (
	Claude = "claude"
	GitHub = "github"
)

// How a sign-in signs someone in.
const (
	HowLogin  = "login"
	HowToken  = "token"
	HowOffice = "office"
)

type use struct {
	Use   string `json:"use"`
	Token string `json:"token,omitempty"`
}

type seen struct {
	Claude string `json:"claude,omitempty"`
	Github string `json:"github,omitempty"`
}

// saved is an account's signins.json. Unset: its own login, in its folder; a token pasted from
// `claude setup-token` (or an API key); or the office machine's own (admins). seen is who the last
// look found each signed in as, so workers can start before the next look.
type saved struct {
	Claude *use  `json:"claude,omitempty"`
	Github *use  `json:"github,omitempty"`
	Seen   *seen `json:"seen,omitempty"`
}

func (s *saved) of(which string) *use {
	if which == GitHub {
		return s.Github
	}
	return s.Claude
}

func (s *saved) set(which string, u *use) {
	if which == GitHub {
		s.Github = u
	} else {
		s.Claude = u
	}
}

func (s *saved) seenAs(which string) string {
	if s.Seen == nil {
		return ""
	}
	if which == GitHub {
		return s.Seen.Github
	}
	return s.Seen.Claude
}

// flow is a sign-in the office is running for someone.
type flow struct {
	stop func()
	// Types into it: the code from Claude's sign-in page.
	write func(string)
}

// state is one sign-in as the office last saw it (protocol.SignInState without How).
type state struct {
	Status  string
	Who     string
	Pending *protocol.SignInStatePending
	Error   string
}

type live struct {
	claude, github state
	flows          map[string]*flow
	looking        chan struct{}
	lookedAt       time.Time
}

func (l *live) of(which string) *state {
	if which == GitHub {
		return &l.github
	}
	return &l.claude
}

// Result is a command run to the end: its exit code (-1 when it couldn't start or was stopped),
// stdout trimmed, and the last thing it said on stderr (or why it failed).
type Result struct {
	Code int
	Out  string
	Last string
}

// Runner runs a command to the end, with input on its stdin when it's not "".
type Runner func(cmd string, args []string, env map[string]string, input string) Result

// Options are what SignIns runs with.
type Options struct {
	// DataDir is the office's .agent-office folder.
	DataDir string
	// Claude and Gh are the `claude` and `gh` binaries, or "" when they aren't installed.
	Claude, Gh string
	// Base is the office's own environment, which everyone's is built on.
	Base func() map[string]string
	// MayUseOffice says whether the account may use the office's own sign-ins (admins).
	MayUseOffice func(accountID string) bool
	// OnChange is told when someone's sign-ins changed. It's called with no lock held.
	OnChange func(accountID string)
	// Run runs `claude` and `gh`: nil for the real thing.
	Run Runner
}

// SignIns is everyone's own Claude and GitHub sign-ins.
type SignIns struct {
	o     Options
	homes string
	mu    sync.Mutex
	live  map[string]*live
	// bg is what runs on after a call returned: a look, a gone account's sign-out.
	bg sync.WaitGroup
}

func New(o Options) *SignIns {
	if o.Run == nil {
		o.Run = run
	}
	if o.OnChange == nil {
		o.OnChange = func(string) {}
	}
	if o.MayUseOffice == nil {
		o.MayUseOffice = func(string) bool { return false }
	}
	return &SignIns{o: o, homes: filepath.Join(o.DataDir, "homes"), live: map[string]*live{}}
}

// Valid says whether id is an account id the office keeps a folder for.
func Valid(id string) bool { return accountID.MatchString(id) }

func ptr[T any](v T) *T { return &v }

// State is id's sign-ins, for their ⚙️ window.
func (s *SignIns) State(id string) protocol.SignInsState {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.load(id)
	l := s.get(id)
	out := func(which string) protocol.SignInState {
		st := l.of(which)
		r := protocol.SignInState{Status: st.Status, How: s.how(id, sv, which), Pending: st.Pending}
		if st.Who != "" {
			r.Who = ptr(st.Who)
		}
		if st.Error != "" {
			r.Error = ptr(st.Error)
		}
		return r
	}
	return protocol.SignInsState{Claude: out(Claude), Github: out(GitHub), Office: s.o.MayUseOffice(id)}
}

// ClaudeReady says whether id has a Claude sign-in its workers can start on, as far as the last look knows.
func (s *SignIns) ClaudeReady(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.load(id)
	return s.how(id, sv, Claude) != HowLogin || sv.seenAs(Claude) != ""
}

// GithubReady says whether id has a GitHub sign-in the office can act as.
func (s *SignIns) GithubReady(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.load(id)
	return s.how(id, sv, GitHub) == HowOffice || sv.seenAs(GitHub) != ""
}

// Ready is ClaudeReady or GithubReady.
func (s *SignIns) Ready(id, which string) bool {
	if which == Claude {
		return s.ClaudeReady(id)
	}
	return s.GithubReady(id)
}

// Why is what to tell someone who needs which signed in first.
func Why(which string) string {
	if which == Claude {
		return "Sign in to Claude first (" + helpWhere + "): your workers run on your own Claude plan"
	}
	return "Sign in to GitHub first (" + helpWhere + "): the office acts on GitHub as you"
}

// Why is the package's Why, for whoever holds a SignIns.
func (s *SignIns) Why(which string) string { return Why(which) }

// ClaudeKey says which Claude sign-in id's workers run on, so its plan limits are read again when
// it changes: "" when it's the office's own.
func (s *SignIns) ClaudeKey(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.load(id)
	how := s.how(id, sv, Claude)
	if how == HowOffice {
		return ""
	}
	tail := ""
	if u := sv.of(Claude); u != nil && u.Use == "token" {
		t := utf16.Encode([]rune(u.Token))
		tail = string(utf16.Decode(t[max(0, len(t)-12):]))
	}
	return how + ":" + tail + ":" + sv.seenAs(Claude)
}

// GithubLogin is the GitHub login id acts as (for "you" on comments); "" when it's the office's own or none.
func (s *SignIns) GithubLogin(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.load(id)
	if s.how(id, sv, GitHub) != HowLogin {
		return ""
	}
	return strings.TrimPrefix(sv.seenAs(GitHub), "@")
}

// Apply puts id's own sign-ins in place of the office's in env (changed in place, and returned).
// dirs are where a worker is about to start, to carry over the office's folder trust. only is
// Claude or GitHub for just that one, "" for both.
func (s *SignIns) Apply(id string, env map[string]string, dirs []string, only string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.apply(id, env, dirs, only)
}

func (s *SignIns) apply(id string, env map[string]string, dirs []string, only string) map[string]string {
	if !Valid(id) {
		return env
	}
	sv := s.load(id)
	home := s.prepare(id)
	if only != GitHub && s.how(id, sv, Claude) != HowOffice {
		for _, k := range claudeVars {
			delete(env, k)
		}
		env["CLAUDE_CONFIG_DIR"] = filepath.Join(home, "claude")
		if sv.Claude != nil && sv.Claude.Use == HowToken {
			if apiKey.MatchString(sv.Claude.Token) {
				env["ANTHROPIC_API_KEY"] = sv.Claude.Token
			} else {
				env["CLAUDE_CODE_OAUTH_TOKEN"] = sv.Claude.Token
			}
		}
		if len(dirs) > 0 {
			s.trust(env["CLAUDE_CONFIG_DIR"], dirs)
		}
	}
	if only != Claude && s.how(id, sv, GitHub) != HowOffice {
		for _, k := range githubVars {
			delete(env, k)
		}
		env["GH_CONFIG_DIR"] = filepath.Join(home, "gh")
		env["GIT_CONFIG_GLOBAL"] = filepath.Join(home, "gitconfig")
	}
	return env
}

// GhAs is how the office runs gh and git for id: as them (their environment, as KEY=value), as
// itself (nil, an admin's choice), or a reason it can't.
func (s *SignIns) GhAs(id string) ([]string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.load(id)
	if s.how(id, sv, GitHub) == HowOffice {
		return nil, ""
	}
	if sv.seenAs(GitHub) == "" {
		return nil, Why(GitHub)
	}
	return Environ(s.apply(id, s.o.Base(), nil, GitHub)), ""
}

// Environ is env as KEY=value, the way exec takes it.
func Environ(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for _, k := range slices.Sorted(maps.Keys(env)) {
		out = append(out, k+"="+env[k])
	}
	return out
}

// Look looks at who id is signed in as, now if force, else unless it just did. It returns once
// the look is done (or the one already under way).
func (s *SignIns) Look(id string, force bool) {
	if !Valid(id) {
		return
	}
	s.mu.Lock()
	l := s.get(id)
	if ch := l.looking; ch != nil {
		s.mu.Unlock()
		<-ch
		return
	}
	if !force && time.Since(l.lookedAt) < lookGap {
		s.mu.Unlock()
		return
	}
	ch := make(chan struct{})
	l.looking = ch
	s.mu.Unlock()
	var wg sync.WaitGroup
	wg.Go(func() { s.lookClaude(id, l) })
	wg.Go(func() { s.lookGithub(id, l) })
	wg.Wait()
	s.mu.Lock()
	l.lookedAt = time.Now()
	l.looking = nil
	s.mu.Unlock()
	close(ch)
	s.o.OnChange(id)
}

// Start starts signing id in from the office. The page to open comes through State. It returns
// why it can't, or "".
func (s *SignIns) Start(id, which string) string {
	if !Valid(id) {
		return ""
	}
	if which == GitHub {
		return s.startGithub(id)
	}
	return s.startClaude(id)
}

// Code is the code Claude's sign-in page showed, typed in where `claude auth login` waits for it.
func (s *SignIns) Code(id, code string) string {
	s.mu.Lock()
	l := s.get(id)
	f := l.flows[Claude]
	if f == nil || f.write == nil {
		s.mu.Unlock()
		return "Start signing in to Claude first"
	}
	clean := strings.TrimSpace(code)
	if n := len(utf16.Encode([]rune(clean))); n < 8 || n > 2048 || !codeChars.MatchString(clean) {
		s.mu.Unlock()
		return "That doesn't look like the code from Claude's sign-in page"
	}
	f.write(clean + "\r")
	pending := protocol.SignInStatePending{}
	if l.claude.Pending != nil {
		pending = *l.claude.Pending
	}
	pending.Sent = ptr(true)
	l.claude.Pending, l.claude.Error = &pending, ""
	s.mu.Unlock()
	s.o.OnChange(id)
	return ""
}

// Cancel stops a sign-in under way, and looks again.
func (s *SignIns) Cancel(id, which string) {
	s.mu.Lock()
	s.stop(id, which)
	s.mu.Unlock()
	s.Look(id, true)
}

// Token takes a pasted token: from `claude setup-token` (or an API key), or a GitHub token. It
// returns why it didn't take, or "".
func (s *SignIns) Token(id, which, raw string) string {
	if !Valid(id) {
		return ""
	}
	token := strings.TrimSpace(raw)
	s.mu.Lock()
	s.stop(id, which)
	if which == Claude {
		if !claudeToken.MatchString(token) {
			s.mu.Unlock()
			return "That isn't a token from `claude setup-token` (sk-ant-oat01-…) or an Anthropic API key (sk-ant-api03-…)"
		}
		sv := s.load(id)
		sv.Claude = &use{Use: HowToken, Token: token}
		s.save(id, sv)
		// Claude asks once before it uses an API key from the environment; this one is theirs, so it's approved.
		if apiKey.MatchString(token) {
			s.seed(filepath.Join(s.prepare(id), "claude"), func(c map[string]any) {
				r, _ := c["customApiKeyResponses"].(map[string]any)
				if r == nil {
					r = map[string]any{"approved": []any{}, "rejected": []any{}}
					c["customApiKeyResponses"] = r
				}
				approved, _ := r["approved"].([]any)
				tail := jsSliceEnd(token, 20)
				if !slices.Contains(approved, any(tail)) {
					r["approved"] = append(approved, tail)
				}
			})
		}
		s.mu.Unlock()
		s.Look(id, true)
		return ""
	}
	if s.o.Gh == "" {
		s.mu.Unlock()
		return "The GitHub CLI (gh) isn't installed on the office's machine"
	}
	if !githubToken.MatchString(token) {
		s.mu.Unlock()
		return "That doesn't look like a GitHub token (ghp_…, github_pat_…)"
	}
	sv := s.load(id)
	sv.Github = nil
	s.save(id, sv)
	env := s.githubEnv(id)
	s.mu.Unlock()
	r := s.o.Run(s.o.Gh, []string{"auth", "login", "--hostname", "github.com", "--with-token", "--insecure-storage"}, env, token+"\n")
	s.Look(id, true)
	if r.Code == 0 {
		return ""
	}
	last := r.Last
	if last == "" {
		last = "gh auth login failed"
	}
	return "GitHub didn't take that token: " + last
}

// UseOffice has id use the office machine's own sign-in (admins only). It returns why it can't, or "".
func (s *SignIns) UseOffice(id, which string) string {
	if !Valid(id) {
		return ""
	}
	if !s.o.MayUseOffice(id) {
		return "Only admins can use the office's own sign-ins"
	}
	s.mu.Lock()
	s.stop(id, which)
	sv := s.load(id)
	sv.set(which, &use{Use: HowOffice})
	s.save(id, sv)
	s.mu.Unlock()
	s.bg.Go(func() { s.Look(id, true) })
	return ""
}

// SignOut signs id out of which.
func (s *SignIns) SignOut(id, which string) {
	if !Valid(id) {
		return
	}
	s.mu.Lock()
	s.stop(id, which)
	sv := s.load(id)
	how := s.how(id, sv, which)
	s.mu.Unlock()
	if how == HowLogin {
		s.logout(id, which)
	}
	s.mu.Lock()
	sv = s.load(id)
	sv.set(which, nil)
	if sv.Seen != nil {
		if which == GitHub {
			sv.Seen.Github = ""
		} else {
			sv.Seen.Claude = ""
		}
	}
	s.save(id, sv)
	if which == GitHub {
		s.writeGitConfig(id, nil)
	}
	s.mu.Unlock()
	s.Look(id, true)
}

// Forget signs a gone account's logins out and deletes its folder.
func (s *SignIns) Forget(id string) {
	if !Valid(id) {
		return
	}
	s.mu.Lock()
	s.stop(id, Claude)
	s.stop(id, GitHub)
	delete(s.live, id)
	s.mu.Unlock()
	home := filepath.Join(s.homes, id)
	if _, err := os.Stat(home); err != nil {
		return
	}
	// On a Mac, Claude keeps the login in the keychain, not the folder: sign out so it goes too.
	s.bg.Go(func() {
		s.logout(id, Claude)
		if err := os.RemoveAll(home); err != nil {
			log.Printf("agent-office: couldn't delete %s: %v", home, err)
		}
	})
}

// Prune deletes the folders of accounts that no longer exist (revoked from the terminal meanwhile).
func (s *SignIns) Prune(accounts map[string]bool) {
	entries, err := os.ReadDir(s.homes)
	if err != nil {
		return
	}
	for _, e := range entries {
		if n := e.Name(); Valid(n) && !accounts[n] {
			s.Forget(n)
		}
	}
}

// Shutdown stops every sign-in under way.
func (s *SignIns) Shutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.live {
		s.stop(id, Claude)
		s.stop(id, GitHub)
	}
}

// Wait waits for what still runs on after the calls made so far.
func (s *SignIns) Wait() { s.bg.Wait() }

// ---------------------------------------------------------------------------

// how is how which signs id in. A demoted admin's "office" no longer counts: back to their own.
func (s *SignIns) how(id string, sv saved, which string) string {
	u := sv.of(which)
	switch {
	case u != nil && u.Use == HowOffice:
		if s.o.MayUseOffice(id) {
			return HowOffice
		}
		return HowLogin
	case u != nil && u.Use == HowToken:
		return HowToken
	}
	return HowLogin
}

func (s *SignIns) get(id string) *live {
	l := s.live[id]
	if l == nil {
		sv := s.load(id)
		l = &live{flows: map[string]*flow{}}
		for _, which := range []string{Claude, GitHub} {
			if who := sv.seenAs(which); who != "" {
				*l.of(which) = state{Status: "ok", Who: who}
			} else {
				*l.of(which) = state{Status: "none"}
			}
		}
		s.live[id] = l
	}
	return l
}

func (s *SignIns) home(id string) string { return filepath.Join(s.homes, id) }

// prepare is the account's folder, made on first use.
func (s *SignIns) prepare(id string) string {
	home := s.home(id)
	if _, err := os.Stat(filepath.Join(home, "gitconfig")); err != nil {
		for _, d := range []string{s.homes, home, filepath.Join(home, "claude"), filepath.Join(home, "gh")} {
			_ = os.MkdirAll(d, 0o700)
		}
		s.seed(filepath.Join(home, "claude"), nil)
		s.writeGitConfig(id, nil)
	}
	return home
}

func (s *SignIns) load(id string) saved {
	var sv saved
	if !Valid(id) {
		return sv
	}
	raw, err := os.ReadFile(filepath.Join(s.home(id), "signins.json"))
	if err != nil || json.Unmarshal(raw, &sv) != nil {
		return saved{}
	}
	return sv
}

func (s *SignIns) save(id string, sv saved) {
	s.prepare(id)
	raw, _ := json.MarshalIndent(sv, "", "  ")
	if err := os.WriteFile(filepath.Join(s.home(id), "signins.json"), raw, 0o600); err != nil {
		log.Printf("agent-office: couldn't save %s's sign-ins: %v", id, err)
	}
}

// stop stops which's sign-in under way for id; s.mu is held.
func (s *SignIns) stop(id, which string) {
	l := s.live[id]
	if l == nil || l.flows[which] == nil {
		return
	}
	f := l.flows[which]
	delete(l.flows, which)
	f.stop()
	st := l.of(which)
	st.Status, st.Pending = "none", nil
	if st.Who != "" {
		st.Status = "ok"
	}
}

// claudeEnv is the environment for `claude` run as id's own login (never a pasted token or the office's).
func (s *SignIns) claudeEnv(id string) map[string]string {
	env := s.o.Base()
	for _, k := range claudeVars {
		delete(env, k)
	}
	env["CLAUDE_CONFIG_DIR"] = filepath.Join(s.prepare(id), "claude")
	return env
}

func (s *SignIns) githubEnv(id string) map[string]string {
	env := s.o.Base()
	for _, k := range githubVars {
		delete(env, k)
	}
	home := s.prepare(id)
	env["GH_CONFIG_DIR"] = filepath.Join(home, "gh")
	env["GIT_CONFIG_GLOBAL"] = filepath.Join(home, "gitconfig")
	return env
}

func (s *SignIns) startClaude(id string) string {
	if s.o.Claude == "" {
		return "Claude Code isn't installed where the office can run it — paste a token from `claude setup-token` instead"
	}
	s.mu.Lock()
	s.stop(id, Claude)
	l := s.get(id)
	// BROWSER=true: Claude "opens" the page with the `true` command and just prints it, for the browser to show.
	env := s.claudeEnv(id)
	env["BROWSER"], env["TERM"] = "true", "xterm-256color"
	f := &flow{}
	var out string
	// Where the output after the code was sent starts, to tell a wrong code apart from the first ask.
	sentAt := -1
	var timer *time.Timer
	onData := func(d string) {
		s.mu.Lock()
		out = jsSliceEnd(out+d, 50_000)
		if l.flows[Claude] != f {
			s.mu.Unlock()
			return
		}
		text := plain(out)
		changed := false
		if l.claude.Pending == nil || l.claude.Pending.Url == nil {
			if url := claudeURL.FindString(text); url != "" {
				l.claude = state{Status: "busy", Pending: &protocol.SignInStatePending{Url: ptr(url)}}
				changed = true
			}
		} else if sentAt >= 0 && sentAt <= len(out) && complaint.MatchString(plain(out[sentAt:])) {
			// Still running after complaining: the code didn't take, and it waits for another.
			said := lastWords(out[sentAt:])
			sentAt = -1
			if said == "" {
				said = "That code didn't work — copy it again, or start over"
			}
			l.claude = state{Status: "busy", Pending: &protocol.SignInStatePending{Url: l.claude.Pending.Url}, Error: said}
			changed = true
		}
		s.mu.Unlock()
		if changed {
			s.o.OnChange(id)
		}
	}
	onExit := func(code int) {
		s.mu.Lock()
		if timer != nil {
			timer.Stop()
		}
		if l.flows[Claude] != f {
			s.mu.Unlock()
			return
		}
		delete(l.flows, Claude)
		if code == 0 {
			// Signed in with its own login: that's what its workers use from now on.
			sv := s.load(id)
			sv.Claude = nil
			s.save(id, sv)
			l.claude = state{Status: "busy"}
		} else {
			said := lastWords(out)
			if said == "" {
				said = "Signing in stopped before it finished"
			}
			l.claude = state{Status: "none", Error: said}
		}
		s.mu.Unlock()
		s.o.OnChange(id)
		s.Look(id, true)
	}
	// Wide, so the link comes out on one line.
	p, err := pty.Run(pty.SpawnOpts{File: s.o.Claude, Args: []string{"auth", "login", "--claudeai"}, Cwd: s.home(id), Env: env, Cols: 4000, Rows: 40}, onData, func(code int) { go onExit(code) })
	if err != nil {
		s.mu.Unlock()
		return "Couldn't start Claude Code's sign-in: " + err.Error()
	}
	f.stop = p.Kill
	f.write = func(data string) {
		sentAt = len(out)
		p.Write(data)
	}
	timer = time.AfterFunc(flowTime, p.Kill)
	l.flows[Claude] = f
	l.claude = state{Status: "busy", Pending: &protocol.SignInStatePending{}}
	s.mu.Unlock()
	s.o.OnChange(id)
	return ""
}

func (s *SignIns) startGithub(id string) string {
	if s.o.Gh == "" {
		return "The GitHub CLI (gh) isn't installed on the office's machine"
	}
	s.mu.Lock()
	s.stop(id, GitHub)
	l := s.get(id)
	env := s.githubEnv(id)
	env["BROWSER"], env["GH_BROWSER"] = "true", "true"
	// Over pipes, gh prints the one-time code and the page, then waits for GitHub to say yes.
	cmd := exec.Command(s.o.Gh, "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web", "--insecure-storage", "--skip-ssh-key")
	cmd.Dir, cmd.Env = s.home(id), Environ(env)
	f := &flow{stop: func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}}
	stdin, _ := cmd.StdinPipe()
	stdout, err1 := cmd.StdoutPipe()
	stderr, err2 := cmd.StderrPipe()
	err := errors.Join(err1, err2)
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		l.github = state{Status: "none", Error: "Couldn't start gh: " + err.Error()}
		s.mu.Unlock()
		s.o.OnChange(id)
		return ""
	}
	_ = stdin // kept open: gh waits on it as on a terminal
	var out string
	onData := func(d []byte) {
		s.mu.Lock()
		out = jsSliceEnd(out+string(d), 20_000)
		if l.flows[GitHub] != f || (l.github.Pending != nil && l.github.Pending.Code != nil) {
			s.mu.Unlock()
			return
		}
		m := ghCode.FindStringSubmatch(out)
		if m == nil {
			s.mu.Unlock()
			return
		}
		url := ghDevice.FindString(out)
		if url == "" {
			url = "https://github.com/login/device"
		}
		l.github = state{Status: "busy", Pending: &protocol.SignInStatePending{Url: ptr(url), Code: ptr(m[1])}}
		s.mu.Unlock()
		s.o.OnChange(id)
	}
	var readers sync.WaitGroup
	for _, r := range []interface{ Read([]byte) (int, error) }{stdout, stderr} {
		readers.Go(func() {
			buf := make([]byte, 4096)
			for {
				n, err := r.Read(buf)
				if n > 0 {
					onData(buf[:n])
				}
				if err != nil {
					return
				}
			}
		})
	}
	timer := time.AfterFunc(flowTime, f.stop)
	go func() {
		readers.Wait()
		werr := cmd.Wait()
		timer.Stop()
		_ = stdin.Close()
		s.mu.Lock()
		if l.flows[GitHub] != f {
			s.mu.Unlock()
			return
		}
		delete(l.flows, GitHub)
		if werr == nil {
			sv := s.load(id)
			sv.Github = nil
			s.save(id, sv)
			l.github = state{Status: "busy"}
		} else {
			said := lastWords(out)
			if said == "" {
				said = "Signing in stopped before it finished"
			}
			l.github = state{Status: "none", Error: said}
		}
		s.mu.Unlock()
		s.o.OnChange(id)
		s.Look(id, true)
	}()
	l.flows[GitHub] = f
	l.github = state{Status: "busy", Pending: &protocol.SignInStatePending{}}
	s.mu.Unlock()
	s.o.OnChange(id)
	return ""
}

func (s *SignIns) lookClaude(id string, l *live) {
	s.mu.Lock()
	if l.flows[Claude] != nil {
		s.mu.Unlock()
		return
	}
	sv := s.load(id)
	how := s.how(id, sv, Claude)
	if s.o.Claude == "" {
		if how == HowToken {
			l.claude = state{Status: "ok", Who: "a pasted token"}
		} else {
			l.claude = state{Status: "none", Error: "Claude Code isn't installed on the office's machine"}
		}
		s.mu.Unlock()
		return
	}
	env := s.o.Base()
	if how != HowOffice {
		env = s.apply(id, env, nil, Claude)
	}
	s.mu.Unlock()
	r := s.o.Run(s.o.Claude, []string{"auth", "status", "--json"}, env, "")
	var status struct {
		LoggedIn         bool   `json:"loggedIn"`
		Email            string `json:"email"`
		SubscriptionType string `json:"subscriptionType"`
	}
	// Older Claude Code, or it failed: nothing to go on.
	_ = json.Unmarshal([]byte(r.Out), &status)
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.flows[Claude] != nil {
		return
	}
	plan := ""
	if t := status.SubscriptionType; t != "" {
		plan = " · " + strings.ToUpper(t[:1]) + t[1:]
	}
	pasted := "a token"
	if sv.Claude != nil && sv.Claude.Use == HowToken {
		pasted = "a token from claude setup-token"
		if apiKey.MatchString(sv.Claude.Token) {
			pasted = "an API key"
		}
	}
	// A token in the environment is taken on trust: whether it works shows when a worker starts.
	who := ""
	if status.LoggedIn || how == HowToken {
		email := status.Email
		if email == "" {
			email = pasted
		}
		who = email + plan
	}
	if who != "" {
		l.claude = state{Status: "ok", Who: who}
	} else {
		// Signed out, `claude auth status` still answers (and exits 1); anything else went wrong.
		st := state{Status: "none"}
		if r.Out == "" {
			st.Error = r.Last
		}
		l.claude = st
	}
	if how == HowOffice {
		who = ""
	}
	s.remember(id, Claude, who)
}

func (s *SignIns) lookGithub(id string, l *live) {
	s.mu.Lock()
	if l.flows[GitHub] != nil {
		s.mu.Unlock()
		return
	}
	sv := s.load(id)
	how := s.how(id, sv, GitHub)
	if s.o.Gh == "" {
		l.github = state{Status: "none", Error: "The GitHub CLI (gh) isn't installed on the office's machine"}
		s.mu.Unlock()
		return
	}
	env := s.o.Base()
	if how != HowOffice {
		env = s.githubEnv(id)
	}
	s.mu.Unlock()
	r := s.o.Run(s.o.Gh, []string{"api", "user", "--jq", "{login, id, name}"}, env, "")
	var user struct {
		Login string  `json:"login"`
		ID    float64 `json:"id"`
		Name  *string `json:"name"`
	}
	if r.Code == 0 {
		// Not JSON: taken as not signed in.
		_ = json.Unmarshal([]byte(r.Out), &user)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.flows[GitHub] != nil {
		return
	}
	if user.Login != "" {
		l.github = state{Status: "ok", Who: "@" + user.Login}
		if how != HowOffice {
			name := user.Login
			if user.Name != nil && strings.TrimSpace(*user.Name) != "" {
				name = strings.TrimSpace(*user.Name)
			}
			s.writeGitConfig(id, &gitUser{name, fmt.Sprintf("%v+%s@users.noreply.github.com", jsNumber(user.ID), user.Login)})
		}
	} else {
		st := state{Status: "none"}
		if !ghSignedOut.MatchString(r.Last) {
			st.Error = r.Last
		}
		l.github = st
	}
	who := l.github.Who
	if how == HowOffice {
		who = ""
	}
	s.remember(id, GitHub, who)
}

// jsNumber is n as JavaScript prints it in a template string (whole numbers without a decimal point).
func jsNumber(n float64) string {
	if n == float64(int64(n)) {
		return fmt.Sprintf("%d", int64(n))
	}
	return fmt.Sprintf("%v", n)
}

// remember keeps who the last look found, for the next start of the office; s.mu is held.
func (s *SignIns) remember(id, which, who string) {
	sv := s.load(id)
	if sv.seenAs(which) == who {
		return
	}
	if sv.Seen == nil {
		sv.Seen = &seen{}
	}
	if which == GitHub {
		sv.Seen.Github = who
	} else {
		sv.Seen.Claude = who
	}
	s.save(id, sv)
}

func (s *SignIns) logout(id, which string) {
	s.mu.Lock()
	var cmd string
	var args []string
	var env map[string]string
	if which == Claude {
		cmd, args, env = s.o.Claude, []string{"auth", "logout"}, s.claudeEnv(id)
	} else {
		cmd, args, env = s.o.Gh, []string{"auth", "logout", "--hostname", "github.com"}, s.githubEnv(id)
	}
	s.mu.Unlock()
	if cmd != "" {
		s.o.Run(cmd, args, env, "")
	}
	if which == GitHub {
		_ = os.Remove(filepath.Join(s.home(id), "gh", "hosts.yml"))
	}
}

// seed is Claude's own settings in an account's folder: its first-run questions already answered.
func (s *SignIns) seed(dir string, change func(map[string]any)) {
	file := filepath.Join(dir, ".claude.json")
	c := map[string]any{}
	if raw, err := os.ReadFile(file); err == nil {
		if json.Unmarshal(raw, &c) != nil || c == nil {
			c = map[string]any{}
		}
	}
	before := marshal(c, "")
	c["hasCompletedOnboarding"] = true
	if change != nil {
		change(c)
	}
	if bytes.Equal(marshal(c, ""), before) {
		return
	}
	if err := os.WriteFile(file, marshal(c, "  "), 0o600); err != nil {
		log.Printf("agent-office: couldn't write %s: %v", file, err)
	}
}

func marshal(v any, indent string) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", indent)
	_ = e.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n")
}

// trust has the account's Claude trust the folders the office's own Claude trusts: they're the same projects.
func (s *SignIns) trust(configDir string, dirs []string) {
	base := s.o.Base()
	file := filepath.Join(userHome(), ".claude.json")
	if d := base["CLAUDE_CONFIG_DIR"]; d != "" {
		file = filepath.Join(d, ".claude.json")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return
	}
	var office struct {
		Projects map[string]struct {
			HasTrustDialogAccepted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if json.Unmarshal(raw, &office) != nil {
		return
	}
	if !slices.ContainsFunc(dirs, func(d string) bool { return office.Projects[d].HasTrustDialogAccepted }) {
		return
	}
	s.seed(configDir, func(c map[string]any) {
		projects, _ := c["projects"].(map[string]any)
		if projects == nil {
			projects = map[string]any{}
			c["projects"] = projects
		}
		for _, d := range dirs {
			p, _ := projects[d].(map[string]any)
			if p == nil {
				p = map[string]any{}
			}
			p["hasTrustDialogAccepted"] = true
			projects[d] = p
		}
	})
}

func userHome() string {
	h, _ := os.UserHomeDir()
	return h
}

type gitUser struct{ name, email string }

// writeGitConfig is the account's git config: the office's own (included), with gh as the
// credentials for GitHub, so pushes go out as them, and their GitHub name and private email on
// commits once it's known.
func (s *SignIns) writeGitConfig(id string, user *gitUser) {
	home := s.home(id)
	base := s.o.Base()
	xdg := base["XDG_CONFIG_HOME"]
	if xdg == "" {
		xdg = filepath.Join(userHome(), ".config")
	}
	includes := []string{filepath.Join(xdg, "git", "config"), filepath.Join(userHome(), ".gitconfig")}
	if g := base["GIT_CONFIG_GLOBAL"]; g != "" {
		includes = []string{g}
	}
	lines := []string{"# Written by Agent Office: git for this account, on top of the office machine’s own settings.", "[include]"}
	for _, p := range includes {
		lines = append(lines, "\tpath = "+quote(p))
	}
	if s.o.Gh != "" {
		helper := "!'" + strings.ReplaceAll(s.o.Gh, "'", `'\''`) + "' auth git-credential"
		for _, host := range []string{"https://github.com", "https://gist.github.com"} {
			lines = append(lines, "[credential "+quote(host)+"]", "\thelper =", "\thelper = "+quote(helper))
		}
	}
	if user != nil {
		lines = append(lines, "[user]", "\tname = "+quote(user.name), "\temail = "+quote(user.email))
	}
	text := strings.Join(lines, "\n") + "\n"
	file := filepath.Join(home, "gitconfig")
	if raw, err := os.ReadFile(file); err == nil && string(raw) == text {
		return
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		log.Printf("agent-office: couldn't write %s: %v", file, err)
	}
}

var control = regexp.MustCompile(`\p{C}`)

// quote is a value for a git config file, quoted.
func quote(v string) string {
	v = control.ReplaceAllString(v, "")
	v = strings.ReplaceAll(v, `\`, `\\`)
	return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
}

var (
	oscSeq = regexp.MustCompile("\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)")
	csiSeq = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	escSeq = regexp.MustCompile("\x1b[@-_]")
	crlf   = regexp.MustCompile("\r\n?")
	noise  = regexp.MustCompile(`(?i)https?://|paste code|opening browser|press enter`)
)

// plain is terminal output as plain text: no colors, links or cursor moves.
func plain(s string) string {
	s = oscSeq.ReplaceAllString(s, "")
	s = csiSeq.ReplaceAllString(s, "")
	s = escSeq.ReplaceAllString(s, "")
	return crlf.ReplaceAllString(s, "\n")
}

// lastWords is the last thing a command said, minus the link and the prompt, for an error line.
func lastWords(s string) string {
	last := ""
	for _, l := range strings.Split(plain(s), "\n") {
		if l = strings.TrimSpace(l); l != "" && !noise.MatchString(l) {
			last = l
		}
	}
	return jsSlice(last, 300)
}

// jsSlice is s cut to its first n UTF-16 units, as String.slice(0, n).
func jsSlice(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n]))
}

// jsSliceEnd is s's last n UTF-16 units, as String.slice(-n).
func jsSliceEnd(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[len(u)-n:]))
}

// run runs a command to the end; it never fails.
func run(cmd string, args []string, env map[string]string, input string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), lookTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, cmd, args...)
	c.Env = Environ(env)
	c.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &limited{&stdout, 1 << 20}, &limited{&stderr, 1 << 20}
	err := c.Run()
	code := 0
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		code = exit.ExitCode()
	default:
		code = -1
	}
	said := stderr.String()
	if said == "" && err != nil && stdout.Len() == 0 {
		said = err.Error()
		if exit != nil {
			said = "Command failed: " + strings.Join(append([]string{cmd}, args...), " ")
		}
	}
	return Result{Code: code, Out: strings.TrimSpace(stdout.String()), Last: lastWords(said)}
}

// limited keeps at most n bytes of what's written to it.
type limited struct {
	b *bytes.Buffer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.n - l.b.Len(); room > 0 {
		l.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
