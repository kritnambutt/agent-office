package custom

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skill(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n\n# " + name + "\n"
}

func names(set Set) string {
	var out []string
	for _, s := range set.Skills {
		out = append(out, s.Name+"="+s.Description)
	}
	return strings.Join(out, " ")
}

func TestLoad(t *testing.T) {
	// The office's own skills are good ones.
	builtin := Load()
	if names(builtin) == "" || !strings.Contains(names(builtin), "agent-office=") || !strings.Contains(names(builtin), "team-board=") || builtin.Rules != "" {
		t.Fatalf("built in: %s", names(builtin))
	}
	for _, want := range []string{"agent-office", "team-board", "swarm", "swarm-overview", "swarm-narrator", "swarm-monitor", "github", "agent-office-guide", "artifacts"} {
		if !strings.Contains(" "+names(builtin), " "+want+"=Use when") {
			t.Fatalf("built in %s missing or without a description: %s", want, names(builtin))
		}
	}
	machine, floor := t.TempDir(), t.TempDir()
	write(t, filepath.Join(machine, "rules.md"), "  Answer in Thai.  \n")
	write(t, filepath.Join(machine, "rules", "b.md"), "Run the tests.")
	write(t, filepath.Join(machine, "rules", "a.md"), "Keep it lean.")
	write(t, filepath.Join(floor, "rules.md"), "Use pnpm.")
	write(t, filepath.Join(machine, "skills", "deploy", "SKILL.md"), skill("deploy", "machine's"))
	write(t, filepath.Join(machine, "skills", "deploy", "scripts", "go.sh"), "echo go")
	write(t, filepath.Join(floor, "skills", "deploy", "SKILL.md"), skill("deploy", "floor's"))
	write(t, filepath.Join(floor, "skills", "team-board", "SKILL.md"), skill("team-board", "the floor's own board"))
	write(t, filepath.Join(floor, "skills", "Bad Name", "SKILL.md"), skill("Bad Name", "x"))
	write(t, filepath.Join(floor, "skills", "nameless", "SKILL.md"), "# no frontmatter")
	write(t, filepath.Join(floor, "skills", "other", "SKILL.md"), skill("not-other", "x"))
	write(t, filepath.Join(machine, "mcp.json"), `{"mcpServers":{"docs":{"command":"docs-mcp","args":["--stdio"]},"web":{"url":"https://example.com/mcp"},"agent-office":{"command":"x"},"both":{"command":"x","url":"y"}}}`)
	write(t, filepath.Join(floor, "mcp.json"), `{"mcpServers":{"docs":{"command":"floor-docs"}}}`)

	set := Load(machine, filepath.Join(t.TempDir(), "missing"), floor)
	if set.Rules != "Answer in Thai.\n\nKeep it lean.\n\nRun the tests.\n\nUse pnpm." {
		t.Fatalf("rules %q", set.Rules)
	}
	if got := names(set); !strings.Contains(got, "deploy=floor's") || !strings.Contains(got, "team-board=the floor's own board") || len(set.Skills) != 10 {
		t.Fatalf("skills %s", got)
	}
	if len(set.MCP) != 2 || set.MCP["docs"].Command != "floor-docs" || set.MCP["web"].URL == "" {
		t.Fatalf("mcp %+v", set.MCP)
	}

	// Built once, in a folder named for what's in it; the same set comes back to the same folder.
	out := t.TempDir()
	c, err := set.Build(out)
	if err != nil || c == nil {
		t.Fatal(err)
	}
	again, _ := set.Build(out)
	if again.PluginDir != c.PluginDir || filepath.Dir(c.PluginDir) != filepath.Dir(c.RulesFile) {
		t.Fatalf("%+v %+v", c, again)
	}
	for file, want := range map[string]string{
		c.RulesFile: set.Rules + "\n",
		filepath.Join(c.SkillsDir, "deploy", "SKILL.md"):            skill("deploy", "floor's"),
		filepath.Join(c.PluginDir, ".claude-plugin", "plugin.json"): `{"name":"agent-office"`,
		filepath.Join(c.PluginDir, ".mcp.json"):                     `"floor-docs"`,
	} {
		b, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s: %v %q", file, err, b)
		}
	}
	if _, err := os.Stat(filepath.Join(c.SkillsDir, "deploy", "scripts", "go.sh")); err == nil {
		t.Error("the machine's file came with the floor's skill of the same name")
	}
	if c, _ := (Set{}).Build(out); c != nil {
		t.Fatal("an empty set was built")
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestSyncWorktree(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "start")
	// The project has a skill of its own with a name the office uses too.
	write(t, filepath.Join(repo, ".agents", "skills", "team-board", "SKILL.md"), skill("team-board", "the project's"))
	git(t, repo, "add", ".")
	git(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "skills")
	tree := filepath.Join(t.TempDir(), "wt")
	git(t, repo, "worktree", "add", "-q", "-b", "office/x", tree)

	set := Load()
	if err := SyncWorktree(tree, set.Skills); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(tree, ".agents", "skills", "team-board", "SKILL.md")); !strings.Contains(string(b), "the project's") {
		t.Fatal("wrote over the project's own skill")
	}
	if _, err := os.Stat(filepath.Join(tree, ".agents", "skills", "agent-office", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if status := git(t, tree, "status", "--porcelain"); status != "" {
		t.Fatalf("git sees the office's skills:\n%s", status)
	}
	// Again, with one gone: it goes; the exclude file says each once.
	if err := SyncWorktree(tree, nil); err != nil {
		t.Fatal(err)
	}
	if err := SyncWorktree(tree, set.Skills); err != nil {
		t.Fatal(err)
	}
	if err := SyncWorktree(tree, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tree, ".agents", "skills", "agent-office")); err == nil {
		t.Fatal("a skill the office dropped stayed")
	}
	exclude, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if strings.Count(string(exclude), "/.agents/skills/agent-office/") != 1 {
		t.Fatalf("exclude:\n%s", exclude)
	}
	// A worktree with only the office's (ignored) skills still goes home cleanly.
	SyncWorktree(tree, set.Skills)
	git(t, repo, "worktree", "remove", tree)
}

func TestScope(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom")
	if s := Scope(dir); s.Rules != "" || s.Mcp != "" || len(s.Skills) != 0 || len(s.Problems) != 0 {
		t.Fatalf("empty folder: %+v", s)
	}
	if err := SetRules(dir, "  Run the tests.\n"); err != nil {
		t.Fatal(err)
	}
	if err := SetMCP(dir, `{"mcpServers": {"Bad Name": {"command": "x"}}}`); err == nil || !strings.Contains(err.Error(), "Bad Name") {
		t.Fatalf("bad name: %v", err)
	}
	if err := SetMCP(dir, `{"mcpServers": {"both": {"command": "x", "url": "http://y"}}}`); err == nil {
		t.Fatal("both a command and a url")
	}
	if err := SetMCP(dir, "not json"); err == nil {
		t.Fatal("not json")
	}
	if err := SetMCP(dir, `{"mcpServers": {"docs": {"command": "npx", "args": ["docs"]}}}`); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "skills", "nodesc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skills", "nodesc", "SKILL.md"), []byte("---\nname: nodesc\n---\nhi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Scope(dir)
	if s.Rules != "Run the tests.\n" || !strings.Contains(s.Mcp, `"docs"`) || len(s.Skills) != 0 || len(s.Problems) != 1 || !strings.Contains(s.Problems[0], "nodesc") {
		t.Fatalf("scope %+v", s)
	}
	if strings.Contains(s.Problems[0], dir) {
		t.Fatalf("problem names the whole folder: %q", s.Problems[0])
	}
	if got := Load(dir); got.Rules != "Run the tests." || got.MCP["docs"].Command != "npx" {
		t.Fatalf("load %+v", got)
	}
	if err := SetRules(dir, " "); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "rules.md")); !os.IsNotExist(err) {
		t.Fatal("blank rules left a rules.md")
	}
	if b := Builtins(); len(b) != 9 || b[0].Name != "agent-office" || b[8].Name != "team-board" {
		t.Fatalf("builtins %+v", b)
	}
}
