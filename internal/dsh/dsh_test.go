package dsh

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// testdata/node.json is what the Node office's DSH renderer and session do with the same input
// (scripts/go-dsh-vectors.ts writes it); internal/dsh has to do the same.

func vectors(t *testing.T) *Obj {
	t.Helper()
	raw, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return rec(v)
}

func list(v any) []any { a, _ := v.([]any); return a }

// plain is v as plain JSON values, for comparing.
func plain(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func usageJSON(t *testing.T, u *protocol.Usage) any {
	if u == nil {
		return nil
	}
	return plain(t, u)
}

func TestRendersAsTheNodeOfficeDoes(t *testing.T) {
	cases := rec(vectors(t).at("renders"))
	if len(cases.keys) == 0 {
		t.Fatal("no cases")
	}
	for _, name := range cases.keys {
		c := rec(cases.at(name))
		r := &Renderer{}
		steps, outs := list(c.at("steps")), list(c.at("out"))
		for i, step := range steps {
			s, want := rec(step), rec(outs[i])
			var got Rendered
			switch {
			case s.at("end") != nil:
				got.Text = r.EndTurn(str(s.at("end")))
			case s.at("detail") != nil:
				got.Text = r.ToolDetail(str(s.at("detail")))
			default:
				got = r.Render(s.at("u"))
			}
			if got.Text != str(want.at("text")) {
				t.Errorf("%s, step %d: text\n got %q\nwant %q", name, i, got.Text, str(want.at("text")))
			}
			if s.at("end") != nil || s.at("detail") != nil {
				continue
			}
			if got.Action != str(want.at("action")) || got.Failed != (want.at("failed") == true) {
				t.Errorf("%s, step %d: action %q failed %v, want %q %v", name, i, got.Action, got.Failed, want.at("action"), want.at("failed"))
			}
			if g, w := usageJSON(t, got.Usage), plain(t, want.at("usage")); !reflect.DeepEqual(g, w) {
				t.Errorf("%s, step %d: usage %v, want %v", name, i, g, w)
			}
		}
	}
}

func TestApprovalCardsAsTheNodeOfficeDoes(t *testing.T) {
	cases := list(vectors(t).at("permissions"))
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	lines := []string{"1", "2", "3", "9", "0", "01", "allow-once", "ALLOW ONCE", "reject", " 2 ", "", " ", "x", "Always allow"}
	for i, c := range cases {
		c := rec(c)
		options := PermissionOptions(c.at("params"))
		var want []map[string]any
		for _, o := range list(c.at("options")) {
			o := rec(o)
			want = append(want, map[string]any{"ID": str(o.at("optionId")), "Name": str(o.at("name")), "Kind": str(o.at("kind")), "Once": o.at("once") == true})
		}
		var got []map[string]any
		for _, o := range options {
			got = append(got, map[string]any{"ID": o.ID, "Name": o.Name, "Kind": o.Kind, "Once": o.Once})
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("case %d: options %v, want %v", i, got, want)
		}
		if text := RenderPermission(c.at("params"), options, str(c.at("remembered"))); text != str(c.at("text")) {
			t.Errorf("case %d: card\n got %q\nwant %q", i, text, str(c.at("text")))
		}
		for j, line := range lines {
			got := ""
			if o := PermissionChoice(line, options); o != nil {
				got = o.ID
			}
			if want := str(list(c.at("choices"))[j]); got != want {
				t.Errorf("case %d: %q picks %q, want %q", i, line, got, want)
			}
		}
	}
}

func TestTheSmallMappingsAsTheNodeOfficeDoes(t *testing.T) {
	v := vectors(t)
	for _, c := range list(v.at("toolKinds")) {
		c := rec(c)
		if got := ToolKindAction(c.at("kind"), c.at("name"), c.at("title"), c.at("rawInput")); got != str(c.at("action")) {
			t.Errorf("ToolKindAction(%v, %v, %v) = %q, want %q", c.at("kind"), c.at("name"), c.at("title"), got, c.at("action"))
		}
	}
	for _, c := range list(v.at("usages")) {
		c := rec(c)
		if g, w := usageJSON(t, Usage(c.at("update"))), plain(t, c.at("usage")); !reflect.DeepEqual(g, w) {
			t.Errorf("Usage(%v) = %v, want %v", plain(t, c.at("update")), g, w)
		}
	}
	for _, c := range list(v.at("configs")) {
		c := rec(c)
		var want []ConfigValue
		for _, e := range list(c.at("values")) {
			want = append(want, ConfigValue{str(rec(e).at("value")), str(rec(e).at("name"))})
		}
		if got := ConfigOptionValues(c.at("option")); !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
			t.Errorf("ConfigOptionValues = %v, want %v", got, want)
		}
		for _, r := range list(c.at("resolved")) {
			r := rec(r)
			if got := ResolveConfigValue(str(r.at("input")), c.at("option")); got != str(r.at("value")) {
				t.Errorf("ResolveConfigValue(%q) = %q, want %q", r.at("input"), got, r.at("value"))
			}
		}
	}
	for _, c := range list(v.at("efforts")) {
		c := rec(c)
		if got := Effort(str(c.at("effort"))); got != str(c.at("dsh")) {
			t.Errorf("Effort(%v) = %q, want %q", c.at("effort"), got, c.at("dsh"))
		}
	}
	for _, c := range list(v.at("args")) {
		c := rec(c)
		strs := func(a any) []string {
			out := []string{}
			for _, x := range list(a) {
				out = append(out, str(x))
			}
			return out
		}
		if got, want := Args(str(c.at("profile")), strs(c.at("patches")), strs(c.at("extra"))), strs(c.at("args")); !reflect.DeepEqual(got, want) {
			t.Errorf("Args = %v, want %v", got, want)
		}
	}
}

func TestThePatchKeepsSessionsUnderTheOffice(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data <&>")
	file, err := WritePatch(data)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(file)
	root, _ := json.Marshal(filepath.Join(data, SessionsDir))
	want := "# Written by the office: keep DeepSeek Harness sessions in this checkout.\n- id: session-persistence-jsonl\n  config:\n    root: " +
		strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(root)) + "\n"
	if string(body) != want {
		t.Errorf("patch\n got %q\nwant %q", body, want)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

// ---------------------------------------------------------------------------
// Whole sessions, against the same fake agent the Node office's tests use

type recorded struct {
	mu       sync.Mutex
	Statuses []string
	Output   string
	Actions  []string
	Usage    []any
	Sessions []string
	Prompts  []string
	Exits    []map[string]any
}

func (r *recorded) events(t *testing.T) Events {
	lock := func(f func()) { r.mu.Lock(); defer r.mu.Unlock(); f() }
	return Events{
		Output:   func(s string) { lock(func() { r.Output += s }) },
		Status:   func(s protocol.WorkerStatus) { lock(func() { r.Statuses = append(r.Statuses, string(s)) }) },
		Action:   func(a string) { lock(func() { r.Actions = append(r.Actions, a) }) },
		Usage:    func(u *protocol.Usage) { j := usageJSON(t, u); lock(func() { r.Usage = append(r.Usage, j) }) },
		Session:  func(id string) { lock(func() { r.Sessions = append(r.Sessions, id) }) },
		Prompted: func(s string) { lock(func() { r.Prompts = append(r.Prompts, s) }) },
		Exit: func(code int, err string, quiet bool) {
			lock(func() { r.Exits = append(r.Exits, map[string]any{"code": float64(code), "error": err, "quiet": quiet}) })
		},
	}
}

func (r *recorded) until(t *testing.T, what string, check func() bool) {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for {
		r.mu.Lock()
		ok := check()
		r.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(end) {
			r.mu.Lock()
			defer r.mu.Unlock()
			t.Fatalf("timed out waiting for %s; output so far %q, statuses %v", what, r.Output, r.Statuses)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestSessionsGoAsTheyDoInTheNodeOffice(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node to run the fake agent with")
	}
	fake, _ := filepath.Abs("../../tests/fakes/fake-acp-agent.mjs")
	scenarios := rec(vectors(t).at("sessions"))
	for _, name := range scenarios.keys {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sc := rec(scenarios.at(name))
			root := t.TempDir()
			sessionsFile, answers := filepath.Join(root, "sessions.txt"), filepath.Join(root, "answers.jsonl")
			_ = os.WriteFile(answers, nil, 0o600)
			type run struct {
				s *Session
				r *recorded
			}
			running := map[string]*run{}
			var order []string
			for _, a := range list(sc.at("actions")) {
				a := rec(a)
				if ms, ok := num(a.at("sleep")); ok {
					time.Sleep(time.Duration(ms) * time.Millisecond)
					continue
				}
				if as := str(a.at("start")); as != "" {
					l, env := rec(a.at("launch")), rec(a.at("env"))
					envList := []string{"PATH=" + os.Getenv("PATH"), "DSH_FAKE_SESSIONS=" + sessionsFile, "DSH_FAKE_ANSWER=" + answers}
					for _, k := range env.keyList() {
						envList = append(envList, k+"="+str(env.at(k)))
					}
					file, args := node, []string{fake}
					if str(env.at("DSH_FAKE_BINARY")) == "missing" {
						file, args = filepath.Join(root, "no-such-dsh"), nil
					}
					r := &recorded{Statuses: []string{}, Actions: []string{}, Usage: []any{}, Sessions: []string{}, Prompts: []string{}, Exits: []map[string]any{}}
					s := New(Launch{File: file, Args: args, Cwd: root, Env: envList, Model: str(l.at("model")), Effort: str(l.at("effort")), Resume: str(l.at("resume")), FirstPrompt: str(l.at("firstPrompt"))}, r.events(t))
					running[as] = &run{s, r}
					order = append(order, as)
					s.Start()
					continue
				}
				x := running[str(a.at("on"))]
				value := str(a.at("value"))
				switch {
				case a.at("prompt") != nil:
					x.s.Prompt(str(a.at("prompt")))
				case a.at("input") != nil:
					x.s.WriteInput(str(a.at("input")))
				case a.at("close") != nil:
					x.s.Close()
				case str(a.at("wait")) == "status":
					x.r.until(t, "status "+value, func() bool { return contains(x.r.Statuses, value) })
				case str(a.at("wait")) == "output":
					x.r.until(t, "output "+value, func() bool { return strings.Contains(x.r.Output, value) })
				case str(a.at("wait")) == "prompts":
					x.r.until(t, "prompt "+value, func() bool { return contains(x.r.Prompts, value) })
				default:
					x.r.until(t, "exit", func() bool { return len(x.r.Exits) > 0 })
				}
			}
			for _, n := range order {
				x := running[n]
				x.s.Close()
				x.r.until(t, "exit", func() bool { return len(x.r.Exits) > 0 })
			}
			time.Sleep(50 * time.Millisecond)

			want := rec(sc.at("sessions"))
			for _, n := range order {
				x, w := running[n], plain(t, want.at(n)).(map[string]any)
				x.r.mu.Lock()
				got := plain(t, map[string]any{
					"statuses": x.r.Statuses, "output": x.r.Output, "actions": x.r.Actions, "usage": x.r.Usage,
					"sessions": x.r.Sessions, "prompts": x.r.Prompts, "exits": x.r.Exits,
				}).(map[string]any)
				x.r.mu.Unlock()
				// What the operating system says about a program that isn't there is its own.
				if name == "not running" {
					for _, m := range []map[string]any{got, w} {
						for _, e := range m["exits"].([]any) {
							if e := e.(map[string]any); e["error"] != "" {
								e["error"] = "<no such program>"
							}
						}
					}
				}
				for _, k := range []string{"statuses", "output", "actions", "usage", "sessions", "prompts", "exits"} {
					if !reflect.DeepEqual(got[k], w[k]) {
						t.Errorf("%s %s:\n got %#v\nwant %#v", n, k, got[k], w[k])
					}
				}
			}
			raw, _ := os.ReadFile(answers)
			var gotAnswers []any
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if line != "" {
					var v any
					_ = json.Unmarshal([]byte(line), &v)
					gotAnswers = append(gotAnswers, v)
				}
			}
			if w := plain(t, sc.at("answers")); !reflect.DeepEqual(plain(t, gotAnswers), w) && !(len(gotAnswers) == 0 && len(w.([]any)) == 0) {
				t.Errorf("answers %v, want %v", gotAnswers, w)
			}
		})
	}
}
