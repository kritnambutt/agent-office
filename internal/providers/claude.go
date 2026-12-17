package providers

import (
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/kritnambutt/agent-office/internal/shared"
)

// hookTries is how many times in all a hook that finds the office restarting (its workers keep
// running through that) tries, once a second: long enough for a dev-server reload.
const hookTries = 6

// ClaudeEvents are the Claude Code hook events the office listens to.
var ClaudeEvents = []string{
	"SessionStart", "UserPromptSubmit", "Stop", "Notification", "PermissionRequest",
	"PreToolUse", "PostToolUse", "PostToolUseFailure",
	// The agents it spawns inside its session, for the office to show around its desk.
	"SubagentStart", "SubagentStop",
}

var (
	claudeSetupPrompt = regexp.MustCompile(`(?i)trust this folder|Do you trust the files|Select login method|Choose the text style|Press Enter to continue|Bypass Permissions mode`)
	claudeNotLoggedIn = regexp.MustCompile(`(?i)Not logged in\s*·\s*Run /login|Invalid API key|Please run /login`)
)

const claudeBootHint = "Waiting on a setup prompt (trust / login) — open the terminal"

// ClaudeBlocked is what a Claude worker's desk says when its screen shows it can't take a prompt:
// stuck on a first-run screen, or not signed in on this machine.
func ClaudeBlocked(text string, early bool) string {
	if claudeNotLoggedIn.MatchString(text) {
		return "Claude isn't signed in on this machine — open the terminal and type /login"
	}
	if claudeSetupPrompt.MatchString(text) && early {
		return claudeBootHint
	}
	return ""
}

type claudeSetup struct {
	// Settings is its --settings: the office's hooks.
	Settings string
	// MCP is its --mcp-config: the office's MCP server (with the hooks part).
	MCP string
}

// writeClaudeSettings writes Claude Code's --settings for every worker: each hook event posted to
// the office with curl, or else with the office's own binary.
func writeClaudeSettings(f Floor) string {
	file := filepath.Join(f.DataDir, "claude-hooks.json")
	hooks := obj()
	for _, event := range ClaudeEvents {
		curl := fmt.Sprintf(`curl -sS -m 3 --retry %d --retry-delay 1 --retry-connrefused -X POST -H "Authorization: Bearer $AGENT_OFFICE_HOOK_TOKEN" -H "Content-Type: application/json" `, hookTries-1) +
			`--data-binary @- "$AGENT_OFFICE_HOOK_URL/hooks/claude?worker=$AGENT_OFFICE_WORKER_ID&event=` + event + `"`
		// Minimal VPS images sometimes lack curl; the office's own binary is always there.
		// What the office answers a PreToolUse is Claude Code's answer (the guard's decision, or {}),
		// so that one's printed; the Node office writes every event's the same, answer discarded.
		out := ` >/dev/null 2>&1`
		if event == "PreToolUse" {
			out = ` 2>/dev/null`
		}
		command := `if [ -z "$AGENT_OFFICE_WORKER_ID" ] || [ -z "$AGENT_OFFICE_HOOK_URL" ]; then exit 0; fi; ` +
			`if command -v curl >/dev/null 2>&1; then ` + curl + out + `; ` +
			`else ` + shellJoin(f.Exe, "hook", "claude", event) + out + `; fi; true`
		hooks.set(event, []any{obj("hooks", []any{obj("type", "command", "command", command)})})
	}
	// Looking at the office's workers doesn't need anyone's say-so; hiring and sending home still asks.
	settings := obj("hooks", hooks, "permissions", obj("allow", shared.MCPReadOnly))
	_ = writePrivate(file, jsonText(settings, "  "))
	return file
}

var claude = register(&Adapter{
	ID:              "claude",
	TakesCustom:     true,
	TranscriptUsage: true,
	Prepare: func(f Floor) any {
		s := claudeSetup{Settings: writeClaudeSettings(f)}
		if f.MCP {
			s.MCP = writeClaudeMCPConfig(f)
		}
		return s
	},
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(claudeSetup)
		args := l.Args
		if s.Settings != "" {
			args = append([]string{"--settings", s.Settings}, args...)
		}
		// Ahead of --settings, which ends the list --mcp-config takes.
		if s.MCP != "" {
			args = append([]string{"--mcp-config", s.MCP}, args...)
		}
		// The person's rules, skills and MCP servers, for this session only (internal/custom).
		if c := l.Custom; c != nil {
			if c.PluginDir != "" {
				args = append(args, "--plugin-dir", c.PluginDir)
			}
			if c.Rules != "" {
				args = append(args, "--append-system-prompt", c.Rules)
			}
		}
		// A model or effort chosen for this worker overrides whatever --agent-args set office-wide.
		if m := model(l.Info); m != "" {
			args = append(args, "--model", m)
		}
		if e := effort(l.Info); e != "" {
			args = append(args, "--effort", e)
		}
		// The queue agent only ever adds to the queue: without these it can't touch the checkout.
		if l.Station == "queue" {
			args = append(append(args, "--disallowedTools"), shared.QueueAgentDisallowedTools...)
		}
		if l.Resume != "" {
			args = append(args, "--resume", l.Resume)
		}
		// `--` so a prompt like "- fix login" is never read as an option.
		if l.Prompt != "" {
			args = append(args, "--", l.Prompt)
		}
		return Plan{Args: args}, nil
	},
	SignIn: "claude",
	// SessionStart fires as soon as Claude can take input: still silent, it's blocked on a human.
	BootHint:   claudeBootHint,
	TitleNoise: regexp.MustCompile(`(?i)^claude( code)?$`),
	// Resuming a conversation Claude no longer has ("No conversation found") exits at once.
	FreshIfResumeFails: true,
	Progress:           true,
	Blocked:            ClaudeBlocked,
	NamesTasks:         true,
})

// A custom --agent: the office runs it as it is, and reads it like Claude Code.
var custom = register(&Adapter{
	ID:         "custom",
	Launch:     func(l Launch) (Plan, error) { return Plan{Args: l.Args}, nil },
	Blocked:    ClaudeBlocked,
	NamesTasks: true,
	// It reports on Claude Code's hook route when it speaks Claude Code's hooks.
	HooksAs:         "claude",
	TranscriptUsage: true,
})

// Gemini CLI: an interactive terminal with the first task, keeping its own permission prompts.
var gemini = register(&Adapter{
	ID: "gemini",
	Launch: func(l Launch) (Plan, error) {
		args := l.Args
		if m := model(l.Info); m != "" {
			args = append(args, "--model", m)
		}
		if l.Prompt != "" {
			args = append(args, "--prompt-interactive", l.Prompt)
		}
		return Plan{Args: args, RotateToken: true}, nil
	},
	TitleNoise: regexp.MustCompile(`(?i)^gemini( cli)?$`),
})
