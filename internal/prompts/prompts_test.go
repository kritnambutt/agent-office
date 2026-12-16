package prompts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// Fill is fillPrompt, word for word (scripts/go-prompts-vectors.ts).
func TestFill(t *testing.T) {
	data, err := os.ReadFile("testdata/fill.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Template string
		Vars     map[string]string
		Out      string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		if got := Fill(c.Template, c.Vars); got != c.Out {
			t.Errorf("case %d:\n%q\nwant\n%q", i, got, c.Out)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestStore(t *testing.T) {
	dir := t.TempDir()
	var heard []State
	list := []string{"claude", "codex", "opencode"}
	s := Open(dir, list, "claude", func(st State) { heard = append(heard, st) })
	var nilStore *Store
	if nilStore.Text("queue.worktree") != shared.Prompts["queue.worktree"].Text || nilStore.Agent() != nil {
		t.Fatal("a nil store isn't the defaults")
	}
	for _, c := range []struct {
		id   string
		text *string
		want string
	}{
		{"nope", ptr("x"), "Unknown prompt"},
		{"office.namer", ptr("  "), "That prompt can’t be empty: write something, or put the default back"},
		{"queue.worktree", ptr(strings.Repeat("x", shared.PromptMax+1)), "A prompt can be 20,000 characters at most"},
	} {
		if got := s.SetPrompt(c.id, c.text, "ada"); got != c.want {
			t.Errorf("%s: %q", c.id, got)
		}
	}
	if len(heard) != 0 {
		t.Fatal("a refused change was told")
	}
	if why := s.SetPrompt("queue.worktree", ptr(" Commit\r\nand push. "), "ada"); why != "" {
		t.Fatal(why)
	}
	if s.Text("queue.worktree") != "Commit\nand push." || heard[0].Custom["queue.worktree"].By != "ada" {
		t.Fatalf("%q %+v", s.Text("queue.worktree"), heard)
	}
	// The default's own text puts the default back, as nil does.
	s.SetPrompt("queue.worktree", ptr(shared.Prompts["queue.worktree"].Text), "ada")
	if _, ok := s.State().Custom["queue.worktree"]; ok {
		t.Fatal("the default's own text was kept as a rewrite")
	}
	s.SetPrompt("office.namer", ptr("Name it."), "ada")
	// An optional one may be emptied: then nothing is sent.
	if why := s.SetPrompt("queue.worktree", ptr(" "), "ada"); why != "" || s.Text("queue.worktree") != "" {
		t.Fatalf("emptied: %q", why)
	}

	for _, c := range []struct {
		choice protocol.AgentChoice
		want   string
	}{
		{protocol.AgentChoice{Provider: "grok"}, "Unknown agent provider"},
		{protocol.AgentChoice{Provider: "claude", Model: ptr("--bad")}, "x"},
		{protocol.AgentChoice{Provider: "claude", Effort: ptr(protocol.AgentEffort("unlimited"))}, "x"},
	} {
		if got := s.SetAgent(&c.choice, "ada"); got == "" || c.want != "x" && got != c.want {
			t.Errorf("%+v: %q", c.choice, got)
		}
	}
	if why := s.SetAgent(&protocol.AgentChoice{Provider: "codex", Effort: ptr(protocol.AgentEffort("high"))}, "ada"); why != "" {
		t.Fatal(why)
	}
	if a := s.Agent(); a == nil || a.Provider != "codex" || *a.Effort != "high" || a.Model != nil {
		t.Fatalf("agent %+v", a)
	}

	// The next office finds them; one it can't start any more is forgotten.
	again := Open(dir, list, "claude", nil)
	if again.Text("office.namer") != "Name it." || again.Agent() == nil || again.Agent().Provider != "codex" {
		t.Fatalf("restored %+v", again.State())
	}
	if other := Open(dir, []string{"claude"}, "claude", nil); other.Agent() != nil {
		t.Fatal("kept a provider the office can't start")
	}
	again.SetAgent(nil, "ada")
	if again.Agent() != nil {
		t.Fatal("nil didn't put the default back")
	}
	var saved map[string]any
	data, _ := os.ReadFile(filepath.Join(dir, "prompts.json"))
	if json.Unmarshal(data, &saved) != nil || saved["agent"] != nil {
		t.Fatalf("saved %s", data)
	}
}
