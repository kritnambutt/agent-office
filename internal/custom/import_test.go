package custom

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestImportSetup(t *testing.T) {
	home, _ := filepath.Abs(filepath.Join("testdata", "import-home"))
	s := ReadSetup(home, func(string) string { return "" })

	if want := "## From Claude Code (~/.claude/CLAUDE.md)\n\nAnswer in Thai.\n\n## From Gemini CLI (~/.gemini/GEMINI.md)\n\nPrefer Go."; s.Rules != want {
		t.Fatalf("rules %q", s.Rules)
	}
	if len(s.Skills) != 2 || s.Skills["review"].Description != "Use when reviewing a diff." || string(s.Skills["deploy"].Files["scripts/go.sh"]) != "echo go\n" {
		t.Fatalf("skills %+v", s.Skills)
	}
	if len(s.MCP) != 4 || s.MCP["docs-server"].Command != "docs-mcp" || s.MCP["docs-server"].Env["DOCS_KEY"] != "secret-value" ||
		s.MCP["linear"].Env["LINEAR_TOKEN"] != "t" || s.MCP["figma"].URL == "" || s.MCP["search"].URL != "https://example.com/search" {
		t.Fatalf("mcp %+v", s.MCP)
	}
	if len(s.Hooks) != 1 || len(s.Hooks["Stop"]) != 1 {
		t.Fatalf("hooks %+v", s.Hooks)
	}
	clis := []string{}
	for _, src := range s.Sources {
		clis = append(clis, src.Cli)
	}
	if strings.Join(clis, ",") != "Claude Code,Codex,Cursor,Gemini CLI" {
		t.Fatalf("sources %v", clis)
	}
	skipped := strings.Join(s.Skipped, "\n")
	for _, want := range []string{"~/.codex/AGENTS.md: the same rules", "the skill review in ~/.codex/skills", "the skill Bad", "agent-office in ~/.claude.json", "docs-server in ~/.codex/config.toml", "broken in ~/.cursor/mcp.json", "bad event"} {
		if !strings.Contains(skipped, want) {
			t.Fatalf("skipped lacks %q:\n%s", want, skipped)
		}
	}

	// The preview never shows an env value.
	p := s.Preview("imported")
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "secret-value") || !strings.Contains(string(b), `"env":["DOCS_KEY"]`) || !strings.Contains(string(b), `"run":"docs-mcp --stdio"`) || !strings.Contains(string(b), `"command":"say done"`) {
		t.Fatalf("preview %s", b)
	}

	// Written as a plugin that loads like any other.
	top := t.TempDir()
	if name := SuggestName(top); name != "imported" {
		t.Fatalf("name %s", name)
	}
	if err := s.Write(top, "Bad Name", time.Now()); err == nil {
		t.Fatal("a bad name was taken")
	}
	if err := s.Write(top, "imported", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(top, "imported", time.Now()); err == nil || SuggestName(top) != "imported-2" {
		t.Fatalf("written over: %v", err)
	}
	plugins := Plugins(top)
	if len(plugins) != 1 || !plugins[0].Enabled || plugins[0].Problem != "" || plugins[0].Description != "Imported from Claude Code, Codex, Cursor, Gemini CLI on 17 Dec 2026" ||
		strings.Join(plugins[0].Has, ",") != "rules,skills,mcp,hooks" {
		t.Fatalf("plugins %+v", plugins)
	}
	set := Load(top)
	if !strings.Contains(set.Rules, "Prefer Go.") || len(set.MCP) != 4 || len(set.Hooks["Stop"]) != 1 || !strings.Contains(names(set), "deploy=Use when deploying.") {
		t.Fatalf("loaded %+v", set)
	}
	if _, err := os.Stat(filepath.Join(top, "plugins", "imported.importing")); !os.IsNotExist(err) {
		t.Fatal("left the half-written folder")
	}

	// Nothing found, nothing written.
	empty := ReadSetup(t.TempDir(), nil)
	if !empty.Empty() || len(empty.Sources) != 0 || empty.Write(top, "nothing", time.Now()) == nil {
		t.Fatalf("empty %+v", empty)
	}
}
