package providers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// testdata/node.json is what the Node office's adapters and hook helpers do, written by
// scripts/go-provider-vectors.ts.
type nodeVectors struct {
	Files    map[string]string `json:"files"`
	Launches []struct {
		Name     string            `json:"name"`
		Provider string            `json:"provider"`
		ID       string            `json:"id"`
		Args     []string          `json:"args"`
		Info     map[string]string `json:"info"`
		Prompt   string            `json:"prompt"`
		Resume   string            `json:"resume"`
		Station  string            `json:"station"`
		Env      map[string]string `json:"env"`
		Plan     struct {
			Args          []string          `json:"args"`
			Env           map[string]string `json:"env"`
			RotateToken   bool              `json:"rotateToken"`
			PendingPrompt string            `json:"pendingPrompt"`
			FinishEnv     map[string]string `json:"finishEnv"`
			FinishError   string            `json:"finishError"`
			SessionID     string            `json:"sessionId"`
		} `json:"plan"`
	} `json:"launches"`
	Folders []struct {
		Provider                      string
		Own, First, Both, Left, After *string
	} `json:"folders"`
	Hooks []struct {
		Provider string   `json:"provider"`
		Argv     []string `json:"argv"`
		Stdin    string   `json:"stdin"`
		Status   int      `json:"status"`
		NoOffice bool     `json:"noOffice"`
		Stdout   string   `json:"stdout"`
		Posted   *struct {
			URL  string `json:"url"`
			Auth string `json:"auth"`
			Body any    `json:"body"`
		} `json:"posted"`
	} `json:"hooks"`
}

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func loadVectors(t *testing.T) nodeVectors {
	t.Helper()
	data, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v nodeVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// floorForTest prepares every provider on a floor in a fresh folder, as the Node vectors were.
func floorForTest(t *testing.T) (setups map[string]any, data, cwd string, norm func(string) string) {
	t.Helper()
	root := t.TempDir()
	data, cwd = filepath.Join(root, "data"), filepath.Join(root, "cwd")
	for _, d := range []string{data, cwd} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GROK_HOME", filepath.Join(root, "no-grok"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "no-xdg"))
	setups = map[string]any{}
	for _, a := range All() {
		if a.Prepare != nil {
			setups[a.ID] = a.Prepare(Floor{DataDir: data, Exe: "<exe>"})
		}
	}
	norm = strings.NewReplacer(data, "<data>", cwd, "<cwd>").Replace
	return setups, data, cwd, norm
}

func TestPreparedFilesMatchNode(t *testing.T) {
	v := loadVectors(t)
	_, data, _, norm := floorForTest(t)
	for file, want := range v.Files {
		got, err := os.ReadFile(filepath.Join(data, file))
		if err != nil {
			t.Fatal(err)
		}
		if text := nodeClaudeHooks(norm(string(got))); text != want {
			t.Errorf("%s:\n got %s\nwant %s", file, text, want)
		}
	}
}

func TestLaunchesMatchNode(t *testing.T) {
	v := loadVectors(t)
	setups, _, cwd, norm := floorForTest(t)
	for _, c := range v.Launches {
		a := Get(c.Provider)
		info := &protocol.WorkerInfo{Id: c.ID}
		if m := c.Info["model"]; m != "" {
			info.Model = &m
		}
		if e := c.Info["effort"]; e != "" {
			eff := protocol.AgentEffort(e)
			info.Effort = &eff
		}
		if s := c.Info["sessionId"]; s != "" {
			info.SessionId = &s
		}
		plan, err := a.Launch(Launch{Info: info, Args: append([]string{}, c.Args...), Prompt: c.Prompt, Resume: c.Resume, Station: c.Station, Cwd: cwd, Setup: setups[c.Provider]})
		if err != nil {
			t.Fatalf("%s %s: %v", c.Provider, c.Name, err)
		}
		if a.Exited != nil {
			a.Exited(cwd, info.Id)
		}
		what := c.Provider + " " + c.Name
		picked := ""
		if c.Plan.SessionID == "<uuid>" {
			picked = deref(info.SessionId)
			if !uuidV4.MatchString(picked) {
				t.Errorf("%s: picked session %q", what, picked)
			}
			info.SessionId = &c.Plan.SessionID
		}
		args := make([]string, len(plan.Args))
		for i, arg := range plan.Args {
			if arg == picked {
				arg = "<uuid>"
			}
			args[i] = norm(arg)
		}
		if !reflect.DeepEqual(args, c.Plan.Args) && !(len(args) == 0 && len(c.Plan.Args) == 0) {
			t.Errorf("%s args:\n got %q\nwant %q", what, args, c.Plan.Args)
		}
		want := c.Plan.Env
		// Its hooks run this office's binary through a script, where the Node office ran node and a .cjs.
		if c.Provider == "antigravity" {
			want = map[string]string{"AGENT_OFFICE_AGY_HOOK": "<data>/agent-office-antigravity-hook.sh", "AGENT_OFFICE_NODE": "/bin/sh"}
		}
		env := map[string]string{}
		for k, val := range plan.Env {
			env[k] = norm(val)
		}
		if len(env) > 0 || len(want) > 0 {
			if !reflect.DeepEqual(env, want) {
				t.Errorf("%s env:\n got %v\nwant %v", what, env, want)
			}
		}
		if plan.RotateToken != c.Plan.RotateToken || plan.PendingPrompt != c.Plan.PendingPrompt || deref(info.SessionId) != c.Plan.SessionID {
			t.Errorf("%s: rotate %v pending %q session %q, want %v %q %q", what, plan.RotateToken, plan.PendingPrompt, deref(info.SessionId), c.Plan.RotateToken, c.Plan.PendingPrompt, c.Plan.SessionID)
		}
		if plan.FinishEnv != nil {
			env := map[string]string{}
			for k, val := range c.Env {
				env[k] = val
			}
			err := plan.FinishEnv(env)
			switch {
			case c.Plan.FinishError != "":
				if err == nil || err.Error() != c.Plan.FinishError {
					t.Errorf("%s finish: %v, want %s", what, err, c.Plan.FinishError)
				}
			case err != nil:
				t.Errorf("%s finish: %v", what, err)
			default:
				for k, val := range env {
					env[k] = norm(val)
				}
				if !reflect.DeepEqual(env, c.Plan.FinishEnv) {
					t.Errorf("%s finish env:\n got %v\nwant %v", what, env, c.Plan.FinishEnv)
				}
			}
		} else if c.Plan.FinishEnv != nil || c.Plan.FinishError != "" {
			t.Errorf("%s: no finishEnv", what)
		}
	}
}

func TestFolderHooksMatchNode(t *testing.T) {
	v := loadVectors(t)
	setups, _, cwd, norm := floorForTest(t)
	rel := map[string]string{"antigravity": ".agents/hooks.json", "cursor": ".cursor/hooks.json"}
	for _, c := range v.Folders {
		file := filepath.Join(cwd, rel[c.Provider])
		_ = os.RemoveAll(filepath.Dir(file))
		if c.Own != nil {
			_ = os.MkdirAll(filepath.Dir(file), 0o755)
			_ = os.WriteFile(file, []byte(*c.Own), 0o644)
		}
		snap := func() *string {
			data, err := os.ReadFile(file)
			if err != nil {
				return nil
			}
			s := withoutPostInvocation(norm(string(data)))
			return &s
		}
		a := Get(c.Provider)
		launch := func(id string) {
			if _, err := a.Launch(Launch{Info: &protocol.WorkerInfo{Id: id}, Cwd: cwd, Setup: setups[c.Provider]}); err != nil {
				t.Fatal(err)
			}
		}
		check := func(step string, got, want *string) {
			if (got == nil) != (want == nil) || (got != nil && *got != *want) {
				t.Errorf("%s (own %v) %s:\n got %v\nwant %v", c.Provider, c.Own != nil, step, show(got), show(want))
			}
		}
		launch("one")
		check("first", snap(), c.First)
		launch("two")
		check("both", snap(), c.Both)
		a.Exited(cwd, "one")
		check("left", snap(), c.Left)
		a.Exited(cwd, "two")
		check("after", snap(), c.After)
	}
}

func postedBody(p *struct {
	URL, Auth string
	Body      any
}) (map[string]any, bool) {
	if p == nil {
		return nil, false
	}
	b, ok := p.Body.(map[string]any)
	return b, ok
}

// nodeClaudeHooks is Claude Code's hooks as the Node office writes them: the Go office prints its
// answer to a PreToolUse (the guard's decision) where Node's discards it.
func nodeClaudeHooks(text string) string {
	return strings.NewReplacer(
		`event=PreToolUse\" 2>/dev/null;`, `event=PreToolUse\" >/dev/null 2>&1;`,
		`'PreToolUse' 2>/dev/null;`, `'PreToolUse' >/dev/null 2>&1;`,
	).Replace(text)
}

// withoutPostInvocation is agy's hooks.json without the office's PostInvocation entry, which only
// the Go office asks for (providers.AntigravityEvents): the rest is the Node office's text.
func withoutPostInvocation(text string) string {
	at := strings.Index(text, `"PostInvocation": [`)
	if at < 0 {
		return text
	}
	lineStart := strings.LastIndex(text[:at], "\n") + 1
	indent := text[lineStart:at]
	end := strings.Index(text[at:], "\n"+indent+"]")
	comma := strings.LastIndex(text[:lineStart], ",")
	if end < 0 || comma < 0 {
		return text
	}
	return text[:comma] + text[at+end+len("\n"+indent+"]"):]
}

func show(s *string) string {
	if s == nil {
		return "(none)"
	}
	return *s
}

func TestHookHelpersMatchNode(t *testing.T) {
	v := loadVectors(t)
	var status int
	var posted *struct {
		URL, Auth string
		Body      any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body any
		_ = json.Unmarshal(data, &body)
		posted = &struct {
			URL, Auth string
			Body      any
		}{r.URL.RequestURI(), r.Header.Get("authorization"), body}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	for _, c := range v.Hooks {
		status, posted = c.Status, nil
		env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL, "AGENT_OFFICE_HOOK_TOKEN": "tok", "AGENT_OFFICE_WORKER_ID": "w-1"}
		if c.NoOffice {
			env = map[string]string{}
		}
		var out strings.Builder
		RunHook(append([]string{c.Provider}, c.Argv...), strings.NewReader(c.Stdin), &out, func(k string) string { return env[k] })
		// The Go office's codex helper passes on a call's arguments, for the guard; Node's doesn't.
		if body, isObj := postedBody(posted); isObj && c.Provider == "codex" {
			delete(body, "tool_input")
		}
		what := c.Provider + " " + strings.Join(c.Argv, " ") + " " + c.Stdin[:min(len(c.Stdin), 60)]
		if out.String() != c.Stdout {
			t.Errorf("%s (%d): answered %q, want %q", what, c.Status, out.String(), c.Stdout)
		}
		switch {
		case (posted == nil) != (c.Posted == nil):
			t.Errorf("%s (%d): posted %v, want %v", what, c.Status, posted, c.Posted)
		case posted != nil && (posted.URL != c.Posted.URL || posted.Auth != c.Posted.Auth || !reflect.DeepEqual(posted.Body, c.Posted.Body)):
			t.Errorf("%s (%d):\n posted %v %v %v\n  want %v %v %v", what, c.Status, posted.URL, posted.Auth, posted.Body, c.Posted.URL, c.Posted.Auth, c.Posted.Body)
		}
	}
}
