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
	if got := names(set); !strings.Contains(got, "deploy=floor's") || !strings.Contains(got, "team-board=the floor's own board") || len(set.Skills) != 3 {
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
