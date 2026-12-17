package office

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupCommandScripted(t *testing.T) {
	home := t.TempDir()
	co := filepath.Join(home, "co")
	for _, args := range [][]string{{"init", "-q", co}, {"-C", co, "remote", "add", "origin", "https://github.com/acme/widget.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	env := func(k string) (string, bool) {
		if k == "AGENT_OFFICE_HOME" {
			return home, true
		}
		return "", false
	}
	var out, errOut strings.Builder
	code := SetupCommand([]string{"--projects", filepath.Join(home, "proj"), "--local", co, "--local", filepath.Join(home, "missing")}, home, env, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit %d, want 1 (one --local is missing)\n%s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "acme/widget is floor 1") || !strings.Contains(out.String(), "There's no folder at") {
		t.Fatalf("output:\n%s", out.String())
	}
	floors, err := os.ReadFile(filepath.Join(home, ".agent-office", "floors.json"))
	if err != nil || !strings.Contains(string(floors), `"addedBy": "agent-office setup"`) {
		t.Fatalf("floors.json: %v %s", err, floors)
	}
}
