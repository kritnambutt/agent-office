package providers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// The person's rules, skills and MCP servers reach each CLI for one session.
func TestCustom(t *testing.T) {
	c := &Custom{
		Rules: "Answer in Thai.\n\"Quote\"", RulesFile: "/data/c/rules.md", PluginDir: "/data/c/plugin", SkillsDir: "/data/c/plugin/skills",
		MCP: map[string]MCPServer{"docs": {Command: "docs-mcp", Args: []string{"--stdio"}, Env: map[string]string{"TOKEN": "t\"1"}}, "web": {URL: "https://example.com/mcp"}},
	}
	info := &protocol.WorkerInfo{Id: "w1"}
	plan, err := claude.Launch(Launch{Info: info, Prompt: "go", Custom: c})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(plan.Args, " "); got != "--plugin-dir /data/c/plugin --append-system-prompt Answer in Thai.\n\"Quote\" -- go" {
		t.Fatalf("claude: %q", got)
	}
	plan, _ = claude.Launch(Launch{Info: info, Prompt: "go"})
	if strings.Join(plan.Args, " ") != "-- go" {
		t.Fatalf("claude without: %q", plan.Args)
	}

	want := []string{
		"-c", `developer_instructions="Answer in Thai.\n\"Quote\""`,
		"-c", `mcp_servers.docs.command="docs-mcp"`, "-c", `mcp_servers.docs.args=["--stdio"]`, "-c", `mcp_servers.docs.env={"TOKEN" = "t\"1"}`,
		"-c", `mcp_servers.web.url="https://example.com/mcp"`,
	}
	if got := codexCustomArgs(c); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("codex:\n%s", strings.Join(got, "\n"))
	}
	if codexCustomArgs(nil) != nil {
		t.Fatal("codex without")
	}

	base, err := MergeOpenCodeConfig(`{"instructions":["AGENTS.md"],"mcp":{"mine":{"type":"local","command":["x"]}}}`, "file:///p.mjs", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Instructions []string
		Skills       []string
		MCP          map[string]map[string]any `json:"mcp"`
	}
	if err := json.Unmarshal([]byte(mergeOpenCodeCustom(base, c)), &got); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Instructions, ",") != "AGENTS.md,/data/c/rules.md" || strings.Join(got.Skills, ",") != "/data/c/plugin/skills" ||
		got.MCP["mine"] == nil || got.MCP["web"]["type"] != "remote" || got.MCP["docs"]["environment"] == nil {
		t.Fatalf("opencode: %+v", got)
	}
	if mergeOpenCodeCustom(base, nil) != base {
		t.Fatal("opencode without")
	}
}
