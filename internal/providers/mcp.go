package providers

import (
	"os"
	"path/filepath"
)

// The office's MCP server, for the agents that take one: `<Exe> office-workers mcp`, which lists,
// hires, sends home and tells the floor's workers (internal/officeworkers).

// MCPName is the MCP server's name, which agents put before its tools (mcp__agent-office__send_home).
const MCPName = "agent-office"

// mcpEnv is what the server needs from the worker's environment; Codex hands an MCP server only
// what it's told to.
var mcpEnv = []string{"AGENT_OFFICE_HOOK_URL", "AGENT_OFFICE_WORKER_ID", "AGENT_OFFICE_HOOK_TOKEN", "AGENT_OFFICE_CODE_TOOLS", "AGENT_OFFICE_HANDS", "AGENT_OFFICE_WEB", "AGENT_OFFICE_WEB_COOKIES", "AGENT_OFFICE_BROWSER"}

func mcpArgs() []string { return []string{"office-workers", "mcp"} }

// CodeMCPName is the second server, the office's code tools (`<Exe> office-code mcp`, internal/code):
// Go's office only.
const CodeMCPName = "office-code"

// codeMCPArgs runs it with the CLI's profile, which leaves out the tools the CLI has its own of
// (code.ToolsFor); AGENT_OFFICE_CODE_TOOLS=off in the worker's environment lists none.
func codeMCPArgs(cli string) []string { return []string{"office-code", "mcp", "--profile", cli} }

// BoardMCPName is the third, a /team or /swarm worker's board (`<Exe> office-board mcp`,
// internal/board); its tools say so when the worker has no board.
const BoardMCPName = "office-board"

func boardMCPArgs() []string { return []string{"office-board", "mcp"} }

// HandsMCPName is the fourth, computer use (`<Exe> office-hands mcp`, internal/hands): it lists its
// tools only for a worker with AGENT_OFFICE_HANDS=on, which the office sets when the machine has
// them on.
const HandsMCPName = "office-hands"

func handsMCPArgs() []string { return []string{"office-hands", "mcp"} }

// WebMCPName is the fifth, the web (`<Exe> office-web mcp`, internal/webtools): search, read a page,
// download pictures and videos. It lists its tools only for a worker with AGENT_OFFICE_WEB=on.
const WebMCPName = "office-web"

func webMCPArgs() []string { return []string{"office-web", "mcp"} }

// writeClaudeMCPConfig writes Claude Code's --mcp-config file for the server and returns its path.
// The same for every worker: each one's identity is in its environment, which Claude Code hands its
// MCP servers.
func writeClaudeMCPConfig(f Floor) string {
	file := filepath.Join(f.DataDir, "agent-office-mcp.json")
	config := obj("mcpServers", obj(MCPName, obj("type", "stdio", "command", f.Exe, "args", mcpArgs()),
		CodeMCPName, obj("type", "stdio", "command", f.Exe, "args", codeMCPArgs("claude")),
		BoardMCPName, obj("type", "stdio", "command", f.Exe, "args", boardMCPArgs()),
		HandsMCPName, obj("type", "stdio", "command", f.Exe, "args", handsMCPArgs()),
		WebMCPName, obj("type", "stdio", "command", f.Exe, "args", webMCPArgs())))
	if writePrivate(file, jsonText(config, "  ")) != nil {
		return ""
	}
	return file
}

// codexMCPArgs are Codex's -c overrides for the server, with the office's variables passed on to it.
// TOML basic strings and arrays read JSON's.
func codexMCPArgs(exe string) []string {
	var out []string
	for _, server := range []struct {
		name string
		args []string
	}{{MCPName, mcpArgs()}, {CodeMCPName, codeMCPArgs("codex")}, {BoardMCPName, boardMCPArgs()}, {HandsMCPName, handsMCPArgs()}, {WebMCPName, webMCPArgs()}} {
		key := "mcp_servers." + server.name
		out = append(out, "-c", key+".command="+jsonText(exe, ""), "-c", key+".args="+jsonText(server.args, ""), "-c", key+".env_vars="+jsonText(mcpEnv, ""))
	}
	return out
}

// openCodeMCP is OpenCode's `mcp` config entry for the server; OpenCode hands it its environment.
func openCodeMCP(exe string) map[string]any {
	return map[string]any{
		MCPName:      obj("type", "local", "command", append([]string{exe}, mcpArgs()...), "enabled", true),
		CodeMCPName:  obj("type", "local", "command", append([]string{exe}, codeMCPArgs("opencode")...), "enabled", true),
		BoardMCPName: obj("type", "local", "command", append([]string{exe}, boardMCPArgs()...), "enabled", true),
		HandsMCPName: obj("type", "local", "command", append([]string{exe}, handsMCPArgs()...), "enabled", true),
		WebMCPName:   obj("type", "local", "command", append([]string{exe}, webMCPArgs()...), "enabled", true),
	}
}

// WriteOfficeCommands writes the office's commands into dataDir/bin, each running the office's own
// binary, and returns that directory for the workers' PATH; "" when it couldn't. Rewritten on every
// start, so after an upgrade they run the new binary.
func WriteOfficeCommands(dataDir, exe string) string {
	dir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	scripts := map[string]string{
		"office-queue":    "# Hive Deck's task queue, for the board agents (agent-office office-queue).\nexec " + shellJoin(exe, "office-queue"),
		"office-workers":  "# Hive Deck's workers, for every worker (agent-office office-workers).\nexec " + shellJoin(exe, "office-workers"),
		"office-project":  "# Hand a project task to the next worker (agent-office office-project).\nexec " + shellJoin(exe, "office-project"),
		"office-board":    "# A team's or swarm's shared board: read, post, wait for a mention (agent-office office-board).\nexec " + shellJoin(exe, "office-board"),
		"office-artifact": "# A page for the people watching: a plan, a report, a demo (agent-office office-artifact).\nexec " + shellJoin(exe, "office-artifact"),
		"office-code":     "# The office's code tools: a file's outline, a symbol, its uses (agent-office office-code).\nexec " + shellJoin(exe, "office-code"),
		"office-video":    "# A video clip from words or a picture, with the generator the person picked (agent-office office-video).\nexec " + shellJoin(exe, "office-video"),
		// The office's hooks run some commands through it to cut their output down (internal/squeeze).
		"squeeze": "# A command with its output cut down to what an agent needs (agent-office squeeze).\nexec " + shellJoin(exe, "squeeze", "--store", filepath.Join(dataDir, "squeeze")),
	}
	for name, body := range scripts {
		file := filepath.Join(dir, name)
		if os.WriteFile(file, []byte("#!/bin/sh\n"+body+" \"$@\"\n"), 0o700) != nil || os.Chmod(file, 0o700) != nil {
			return ""
		}
	}
	return dir
}
