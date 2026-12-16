package config

import (
	"reflect"
	"regexp"
	"testing"
)

// load is Load with a throwaway --home and an environment of only vars, as tests/config.test.ts does it.
func load(t *testing.T, vars map[string]string, argv ...string) (*Config, error) {
	t.Helper()
	env := Env(func(k string) (string, bool) { v, ok := vars[k]; return v, ok })
	return Load(append([]string{"--home", t.TempDir(), "--password", "x"}, argv...), env, t.TempDir())
}

func mustLoad(t *testing.T, argv ...string) *Config {
	t.Helper()
	c, err := load(t, nil, argv...)
	if err != nil {
		t.Fatalf("load %v: %v", argv, err)
	}
	return c
}

func wantExit(t *testing.T, code int, re string, argv ...string) {
	t.Helper()
	_, err := load(t, nil, argv...)
	e, ok := err.(*Exit)
	if !ok || e.Code != code || !regexp.MustCompile(re).MatchString(e.Out) {
		t.Fatalf("load %v = %v, want exit %d matching %q", argv, err, code, re)
	}
}

func TestAgentArgsTakesFlagsAsItsValue(t *testing.T) {
	if got := mustLoad(t, "--agent-args", "--model opus").AgentArgs; !reflect.DeepEqual(got, []string{"--model", "opus"}) {
		t.Fatalf("AgentArgs = %q", got)
	}
	// ...and the flag after it is parsed as a flag again.
	if got := mustLoad(t, "--agent-args", "--model opus", "--port", "4999").Port; got != 4999 {
		t.Fatalf("Port = %d", got)
	}
}

func TestAgentArgsStillNeedsAValue(t *testing.T) {
	wantExit(t, 2, `^agent-office: --agent-args needs a value`, "--agent-args")
}

func TestOtherFlagsTreatLeadingDashesAsMissing(t *testing.T) {
	wantExit(t, 2, `^agent-office: --agent needs a value`, "--agent", "--agent-args", "x")
}

func TestHelpExitsZero(t *testing.T) {
	wantExit(t, 0, `--port`, "--help")
}

func TestLoopbackUnlessHostSaysOtherwise(t *testing.T) {
	if h := mustLoad(t).Host; h != "127.0.0.1" {
		t.Fatalf("Host = %q", h)
	}
	if h := mustLoad(t, "--host", "0.0.0.0").Host; h != "0.0.0.0" {
		t.Fatalf("Host = %q", h)
	}
}

func TestNoOpenLeavesTheBrowserAlone(t *testing.T) {
	if !mustLoad(t).Open || mustLoad(t, "--no-open").Open {
		t.Fatal("--no-open not honoured")
	}
}

func TestTurnFromFlagAndEnv(t *testing.T) {
	c, err := load(t, map[string]string{
		"AGENT_OFFICE_TURN": " turn:office:p%40ss@office.example.com:3478  turn:office:p%40ss@office.example.com:3478?transport=tcp ",
	}, "--turn", "turns:relay.example.com:5349")
	if err != nil {
		t.Fatal(err)
	}
	want := []IceServer{
		{URLs: "turn:office.example.com:3478", Username: "office", Credential: "p@ss"},
		{URLs: "turn:office.example.com:3478?transport=tcp", Username: "office", Credential: "p@ss"},
		{URLs: "turns:relay.example.com:5349"},
	}
	if got := c.IceServers[1:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("IceServers = %+v", got)
	}
}

func TestPasswordVerifierIsStable(t *testing.T) {
	home := t.TempDir()
	first, err := Load([]string{"--home", home, "--password", "pw"}, Env(func(string) (string, bool) { return "", false }), home)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Load([]string{"--home", home, "--password", "pw"}, Env(func(string) (string, bool) { return "", false }), home)
	if err != nil {
		t.Fatal(err)
	}
	if first.Secret != again.Secret || !reflect.DeepEqual(first.Verifier, again.Verifier) {
		t.Fatal("secret or verifier changed between starts")
	}
}
