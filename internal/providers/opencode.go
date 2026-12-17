package providers

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/shared"
)

// OpenCode: a plugin the office writes, loaded through OPENCODE_CONFIG_CONTENT, reports its
// statuses and usage.

type openCodeSetup struct {
	Plugin string
	// MCP is the office's MCP server, as its `mcp` config has it (mcp.go); nil for none.
	MCP map[string]any
}

func withoutOpenCodeModel(args []string) []string {
	var clean []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--model" || arg == "-m" {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "--model=") || (strings.HasPrefix(arg, "-m") && len(arg) > 2) {
			continue
		}
		clean = append(clean, arg)
	}
	return clean
}

var openCodeVersions = struct {
	sync.Mutex
	v2 map[string]bool
}{v2: map[string]bool{}}

var openCodeV2 = regexp.MustCompile(`(?i)^(?:opencode\s+)?v?2\.`)

// openCodeArgs: OpenCode v2 moved its interactive terminal to "mini", which gets a private server
// of its own, so commands get this worker's hook token, PATH and configuration.
func openCodeArgs(command string, args []string) []string {
	if slices.Contains(args, "mini") {
		return args
	}
	openCodeVersions.Lock()
	v2, known := openCodeVersions.v2[command]
	openCodeVersions.Unlock()
	if !known {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, command, "--version").Output()
		cancel()
		// Wrappers can run its terminal without knowing --version.
		v2 = err == nil && openCodeV2.MatchString(strings.TrimSpace(string(out)))
		openCodeVersions.Lock()
		openCodeVersions.v2[command] = v2
		openCodeVersions.Unlock()
	}
	if !v2 {
		return args
	}
	server := slices.ContainsFunc(args, func(a string) bool {
		return a == "--standalone" || a == "--server" || strings.HasPrefix(a, "--server=")
	})
	out := []string{"mini"}
	if !server {
		out = append(out, "--standalone")
	}
	return append(out, args...)
}

// MergeOpenCodeConfig puts the office's plugin, and its MCP server when there is one, into the
// inline config OpenCode takes, without touching the person's own config files.
func MergeOpenCodeConfig(existing, plugin string, mcp map[string]any) (string, error) {
	config := newRawObj()
	bad := errors.New("OPENCODE_CONFIG_CONTENT must be valid JSON")
	var plugins []json.RawMessage
	if existing != "" {
		c, err := parseRawObj([]byte(existing))
		if err != nil {
			return "", bad
		}
		config = c
		if config.has("plugin") {
			var ok bool
			if plugins, ok = config.array("plugin"); !ok {
				return "", bad
			}
		}
	}
	mine := json.RawMessage(jsonText(plugin, ""))
	if !slices.ContainsFunc(plugins, func(p json.RawMessage) bool { return jsonText(p, "") == string(mine) }) {
		plugins = append(plugins, mine)
	}
	if plugins == nil {
		plugins = []json.RawMessage{}
	}
	config.setValue("plugin", plugins)
	if mcp != nil {
		theirs := config.obj("mcp")
		if theirs == nil {
			theirs = newRawObj()
		}
		for _, k := range sortedKeys(mcp) {
			theirs.setValue(k, mcp[k])
		}
		config.setValue("mcp", theirs)
	}
	return jsonText(config, ""), nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// fileURL is a file's file:// URL, as Node's pathToFileURL writes it.
func fileURL(file string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(file)}).String()
}

var opencode = register(&Adapter{
	ID:           "opencode",
	TakesCustom:  true,
	PersistUsage: true,
	Prepare: func(f Floor) any {
		file := filepath.Join(f.DataDir, "agent-office-opencode.mjs")
		_ = writePrivate(file, shared.OpenCodePlugin)
		s := openCodeSetup{Plugin: file}
		if f.MCP {
			s.MCP = openCodeMCP(f.Exe)
		}
		return s
	},
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(openCodeSetup)
		m, e := model(l.Info), effort(l.Info)
		args := l.Args
		if l.Resume != "" || m != "" {
			args = withoutOpenCodeModel(args)
		}
		if l.Executable != "" {
			args = openCodeArgs(l.Executable, args)
		}
		if l.Resume == "" && m != "" {
			args = append(args, "--model", m)
		}
		if l.Resume != "" {
			args = append(args, "--session", l.Resume)
		}
		if l.Prompt != "" {
			args = append(args, "--prompt", l.Prompt)
		}
		// Like its model, its effort is for a fresh session: a resumed one carries on with its own.
		if l.Resume != "" {
			m, e = "", ""
		}
		return Plan{Args: args, RotateToken: true, FinishEnv: func(env map[string]string) error {
			env["AGENT_OFFICE_SESSION_ID"] = l.Resume
			// Its effort, which OpenCode's terminal has no flag for: the plugin puts its first message on it.
			env["AGENT_OFFICE_EFFORT"] = e
			env["AGENT_OFFICE_MODEL"] = m
			content, err := MergeOpenCodeConfig(env["OPENCODE_CONFIG_CONTENT"], fileURL(s.Plugin), s.MCP)
			if err != nil {
				return err
			}
			content = mergeOpenCodeCustom(content, l.Custom)
			env["OPENCODE_CONFIG_CONTENT"] = content
			return nil
		}}, nil
	},
})
