package providers

import (
	"regexp"
	"slices"
	"strings"
)

// CodexEvents are Codex's lifecycle hooks the office listens to.
var CodexEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop", "Interrupt", "SubagentStart", "SubagentStop"}

type codexSetup struct {
	Exe string
	// MCP: it gets the office's MCP server (mcp.go).
	MCP bool
}

// codexHookArgs are the config overrides for all its lifecycle hooks. The command is a TOML basic
// string (JSON's escapes are TOML's), so paths with spaces stay whole; the command is shell-quoted.
func codexHookArgs(exe string) []string {
	var args []string
	for _, event := range CodexEvents {
		command := shellJoin(exe, "hook", "codex", event)
		args = append(args, "-c", "hooks."+event+"=[{hooks=[{type=\"command\",command="+jsonText(command, "")+",timeout=3}]}]")
	}
	return args
}

var shortModel = regexp.MustCompile(`^-m.`)

// codexModelArgs puts a worker's own model and reasoning effort on Codex's command line. It takes
// --model only once, so one the office's --agent-args set gives way; the effort is a config
// override, and the last of those wins.
func codexModelArgs(args []string, model, effort string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if model != "" && (arg == "-m" || arg == "--model") {
			i++
		} else if model == "" || !(strings.HasPrefix(arg, "--model=") || shortModel.MatchString(arg)) {
			out = append(out, arg)
		}
	}
	if model != "" {
		out = append(out, "--model", model)
	}
	if effort != "" {
		out = append(out, "-c", "model_reasoning_effort="+jsonText(effort, ""))
	}
	return out
}

var codex = register(&Adapter{
	ID: "codex", TakesCustom: true,
	// Its rollout's token counts, read as its hooks fire and once more as it exits.
	PersistUsage: true,
	ScanOnExit:   true,
	Prepare:      func(f Floor) any { return codexSetup{Exe: f.Exe, MCP: f.MCP} },
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(codexSetup)
		// Resumed too: Codex resumes on whatever its config says now, not the model the session ran on.
		args := codexModelArgs(l.Args, model(l.Info), effort(l.Info))
		args = append(args, codexHookArgs(s.Exe)...)
		if s.MCP {
			args = append(args, codexMCPArgs(s.Exe)...)
			// Codex searches a cached index of the web unless told to search it live; a worker's own
			// --agent-args or config can still say otherwise.
			if !slices.ContainsFunc(l.Args, func(a string) bool { return a == "--search" || strings.Contains(a, "web_search") }) {
				args = append(args, "-c", `web_search="live"`)
			}
		}
		args = append(args, codexCustomArgs(l.Custom)...)
		args = append(args, "--no-alt-screen")
		if l.Resume != "" {
			args = append(args, "resume", l.Resume)
		}
		if l.Prompt != "" {
			args = append(args, "--", l.Prompt)
		}
		return Plan{Args: args, RotateToken: true}, nil
	},
	BootHint: "Open the terminal: complete login and review Office hooks in /hooks",
})
