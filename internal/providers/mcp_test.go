package providers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kritnambutt/hive-deck/internal/protocol"
)

// The office's MCP server goes to Claude Code, Codex and OpenCode as the binary's own
// `office-workers mcp`.
func TestMCPServerForAgents(t *testing.T) {
	dir := t.TempDir()
	f := Floor{DataDir: dir, Exe: "/opt/agent office/agent-office", MCP: true}

	s := claude.Prepare(f).(claudeSetup)
	b, err := os.ReadFile(s.MCP)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "mcpServers": {
    "agent-office": {
      "type": "stdio",
      "command": "/opt/agent office/agent-office",
      "args": [
        "office-workers",
        "mcp"
      ]
    },
    "office-code": {
      "type": "stdio",
      "command": "/opt/agent office/agent-office",
      "args": [
        "office-code",
        "mcp",
        "--profile",
        "claude"
      ]
    },
    "office-board": {
      "type": "stdio",
      "command": "/opt/agent office/agent-office",
      "args": [
        "office-board",
        "mcp"
      ]
    },
    "office-hands": {
      "type": "stdio",
      "command": "/opt/agent office/agent-office",
      "args": [
        "office-hands",
        "mcp"
      ]
    },
    "office-web": {
      "type": "stdio",
      "command": "/opt/agent office/agent-office",
      "args": [
        "office-web",
        "mcp"
      ]
    }
  }
}`
	if string(b) != want || s.MCP != filepath.Join(dir, "agent-office-mcp.json") {
		t.Errorf("claude's --mcp-config %s:\n%s", s.MCP, b)
	}
	plan, _ := claude.Launch(Launch{Info: info("claude"), Setup: s})
	if plan.Args[0] != "--mcp-config" || plan.Args[1] != s.MCP || plan.Args[2] != "--settings" {
		t.Errorf("claude args %q", plan.Args)
	}

	plan, _ = codex.Launch(Launch{Info: info("codex"), Setup: codex.Prepare(f)})
	got := strings.Join(plan.Args, " ")
	for _, a := range []string{
		`-c mcp_servers.agent-office.command="/opt/agent office/agent-office"`,
		`-c mcp_servers.agent-office.args=["office-workers","mcp"]`,
		`-c mcp_servers.agent-office.env_vars=["AGENT_OFFICE_HOOK_URL","AGENT_OFFICE_WORKER_ID","AGENT_OFFICE_HOOK_TOKEN","AGENT_OFFICE_CODE_TOOLS","AGENT_OFFICE_HANDS","AGENT_OFFICE_WEB","AGENT_OFFICE_WEB_COOKIES","AGENT_OFFICE_BROWSER"]`,
		`-c mcp_servers.office-code.args=["office-code","mcp","--profile","codex"]`,
		`-c mcp_servers.office-code.env_vars=["AGENT_OFFICE_HOOK_URL","AGENT_OFFICE_WORKER_ID","AGENT_OFFICE_HOOK_TOKEN","AGENT_OFFICE_CODE_TOOLS","AGENT_OFFICE_HANDS","AGENT_OFFICE_WEB","AGENT_OFFICE_WEB_COOKIES","AGENT_OFFICE_BROWSER"]`,
		`-c mcp_servers.office-board.args=["office-board","mcp"]`,
		`-c mcp_servers.office-hands.args=["office-hands","mcp"]`,
		`-c mcp_servers.office-web.args=["office-web","mcp"]`,
		`-c web_search="live"`,
	} {
		if !strings.Contains(got, a) {
			t.Errorf("codex args lack %s: %s", a, got)
		}
	}

	plan, _ = opencode.Launch(Launch{Info: info("opencode"), Setup: opencode.Prepare(f)})
	env := map[string]string{}
	if err := plan.FinishEnv(env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env["OPENCODE_CONFIG_CONTENT"], `"mcp":{"agent-office":{"type":"local","command":["/opt/agent office/agent-office","office-workers","mcp"],"enabled":true},"office-board":{"type":"local","command":["/opt/agent office/agent-office","office-board","mcp"],"enabled":true},"office-code":{"type":"local","command":["/opt/agent office/agent-office","office-code","mcp","--profile","opencode"],"enabled":true},"office-hands":{"type":"local","command":["/opt/agent office/agent-office","office-hands","mcp"],"enabled":true},"office-web":{"type":"local","command":["/opt/agent office/agent-office","office-web","mcp"],"enabled":true}}`) {
		t.Errorf("opencode config %s", env["OPENCODE_CONFIG_CONTENT"])
	}

	// Without a hook server there's nothing for it to call: no MCP server.
	f.MCP = false
	if claude.Prepare(f).(claudeSetup).MCP != "" || slices.Contains(mustArgs(codex.Launch(Launch{Info: info("codex"), Setup: codex.Prepare(f)})), "mcp_servers.agent-office.command=\"/opt/agent office/agent-office\"") {
		t.Error("an MCP server without a hook server")
	}
}

func TestWriteOfficeCommands(t *testing.T) {
	dir := WriteOfficeCommands(t.TempDir(), "/opt/it's/agent-office")
	b, err := os.ReadFile(filepath.Join(dir, "office-workers"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(b), "exec '/opt/it'\"'\"'s/agent-office' 'office-workers' \"$@\"\n") {
		t.Errorf("%s", b)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "office-workers")); fi.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", fi.Mode())
	}
	b, _ = os.ReadFile(filepath.Join(dir, "squeeze"))
	if want := "exec '/opt/it'\"'\"'s/agent-office' 'squeeze' '--store' '" + filepath.Join(filepath.Dir(dir), "squeeze") + "' \"$@\"\n"; !strings.HasSuffix(string(b), want) {
		t.Errorf("%s", b)
	}
}

func info(id string) *protocol.WorkerInfo { return &protocol.WorkerInfo{Id: id} }

func mustArgs(p Plan, _ error) []string { return p.Args }
