package providers

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// Floor is what a provider is set up with on one floor (Adapter.Prepare).
type Floor struct {
	// DataDir is the floor's data dir, where hook settings, homes and plugins go.
	DataDir string
	// Exe is the office's own binary: the hooks run `<Exe> hook <provider> <event>`, which takes the
	// place of the Node office's .cjs helpers (see hook.go).
	Exe string
	// DshProfile is the DSH profile a DeepSeek Harness worker boots (--dsh-profile).
	DshProfile string
	// MCP hands the agents that take one the office's MCP server, `<Exe> office-workers mcp`
	// (mcp.go): only an office with a hook server for it to call has one.
	MCP bool
}

// Launch is one run of a worker, for its adapter to turn into a command line.
type Launch struct {
	// Info is the worker. An adapter may fill in its session id (Grok picks its own).
	Info *protocol.WorkerInfo
	// Executable is the provider's command resolved for this launch, when it was found.
	Executable string
	// Args is the command line so far: the office's --agent-args when it runs the office's --agent.
	// The adapter's own to change.
	Args []string
	// Prompt is its first message, Resume the session it carries on.
	Prompt, Resume string
	// Station is the board it stands by, for a board agent.
	Station string
	// Cwd is the folder it runs in.
	Cwd string
	// Setup is what Prepare returned on this floor.
	Setup any
	// Custom is what the person added for workers, if anything.
	Custom *Custom
}

// Plan is how a run starts.
type Plan struct {
	Args []string
	// Env is its own environment, on top of the office's.
	Env map[string]string
	// RotateToken: its hooks get a new token for this run.
	RotateToken bool
	// FinishEnv makes the last changes to its environment just before it starts; an error fails the
	// start with that message (a malformed setting).
	FinishEnv func(env map[string]string) error
	// PendingPrompt is a first message its command line can't take: it's typed in once it's up.
	PendingPrompt string
}

// Adapter is what the office needs from one provider, so the worker manager never asks which
// provider a worker runs.
type Adapter struct {
	ID string
	// Prepare runs once per floor, as its workers' manager starts: it writes its hook settings,
	// homes and plugins. What it returns comes back as Launch.Setup.
	Prepare func(Floor) any
	// Launch is its command line and environment for one run.
	Launch func(Launch) (Plan, error)
	// Exited: a run of one of its workers in cwd is over, so what Launch put in that folder can go.
	Exited func(cwd, workerID string)
	// Transport is how it runs: "" in a terminal, "acp" over ACP with the office drawing its terminal.
	Transport string
	// BootHint: it says itself when it's up (a SessionStart hook). Until then it's starting, and
	// still silent a while in, its desk shows this and needs a human.
	BootHint string
	// TakesCustom: its command line takes the rules and skills (Launch.Custom). The others get them
	// ahead of their first message.
	TakesCustom bool
	// TitleNoise is a terminal title that's only its own name.
	TitleNoise *regexp.Regexp
	// FreshIfResumeFails: resuming a conversation it no longer has exits before it ever starts, so a
	// fresh one is started instead.
	FreshIfResumeFails bool
	// Progress: it reports progress with OSC 9;4, which catches a turn ending without a hook.
	Progress bool
	// Blocked is what its desk says when its screen shows it can't be used yet, or "". early: it
	// hasn't started, or was already found blocked.
	Blocked func(text string, early bool) string
	// NamesTasks: the office names its workers' tasks; the others keep their first prompt's.
	NamesTasks bool
	// SignIn is the sign-in a worker hired by an account needs on that account.
	SignIn string
	// HooksAs is the provider whose hook route its workers report on, when not their own (a custom
	// --agent speaks Claude Code's).
	HooksAs string
	// PersistUsage: the usage it reports is saved with its worker, since nothing else keeps it.
	PersistUsage bool
	// TranscriptUsage: the office reads its session's transcript itself for its usage (the tracker
	// in internal/usage) and books it in the budget.
	TranscriptUsage bool
	// ScanOnExit: its process ended, so its numbers are read once more, for the end of its last turn.
	ScanOnExit bool
}

var registry = map[string]*Adapter{}

func register(a *Adapter) *Adapter {
	registry[a.ID] = a
	return a
}

// Get is provider's adapter, if it's one.
func Get(provider string) *Adapter { return registry[provider] }

// All is every provider's adapter.
func All() []*Adapter {
	out := make([]*Adapter, 0, len(registry))
	for _, id := range Order {
		if a := registry[id]; a != nil {
			out = append(out, a)
		}
	}
	return out
}

// Order is the providers in the order the Node office's registry lists them.
var Order = []string{"claude", "opencode", "codex", "antigravity", "grok", "muse", "dsh", "pi", "cursor", "gemini", "custom"}

// TitleNoise says whether a terminal title is only an agent's own name, whichever agent it is.
func TitleNoise(title string) bool {
	for _, a := range registry {
		if a.TitleNoise != nil && a.TitleNoise.MatchString(title) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------

// shellQuote quotes a word for a POSIX shell the way the Node office's hook settings do.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func shellJoin(words ...string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = shellQuote(w)
	}
	return strings.Join(q, " ")
}

// jsonText is JSON.stringify's text for v, indented by indent when it isn't "".
func jsonText(v any, indent string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if indent != "" {
		e.SetIndent("", indent)
	}
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	// JSON.stringify leaves these as they are.
	s := strings.TrimSuffix(b.String(), "\n")
	return strings.NewReplacer(` `, " ", ` `, " ").Replace(s)
}

// writePrivate writes a file only its owner can read, making its folder.
func writePrivate(file, text string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		return err
	}
	return os.Chmod(file, 0o600)
}

// utf16Len is a string's length as JavaScript counts it.
func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func model(info *protocol.WorkerInfo) string  { return deref(info.Model) }
func effort(info *protocol.WorkerInfo) string { return string(deref(info.Effort)) }

// ordered is a JSON object that keeps its keys in the order they were set, as JavaScript's do.
type ordered struct {
	keys []string
	vals map[string]any
}

func obj(kv ...any) *ordered {
	o := &ordered{vals: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		o.set(kv[i].(string), kv[i+1])
	}
	return o
}

func (o *ordered) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(k)
		b.Write(key)
		b.WriteByte(':')
		var v bytes.Buffer
		e := json.NewEncoder(&v)
		e.SetEscapeHTML(false)
		if err := e.Encode(o.vals[k]); err != nil {
			return nil, err
		}
		b.Write(bytes.TrimSuffix(v.Bytes(), []byte("\n")))
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Custom is the rules, skills and MCP servers a worker gets (internal/custom), laid out on disk.
type Custom struct {
	// Rules is every rule, and RulesFile the file that holds them ("" for none).
	Rules, RulesFile string
	// PluginDir is a Claude Code plugin with the skills and the MCP servers; SkillsDir its skills
	// folder ("" for none), which OpenCode takes too.
	PluginDir, SkillsDir string
	MCP                  map[string]MCPServer
	// Skills are the skills in SkillsDir.
	Skills []SkillInfo
}

// SkillInfo is a skill's name and when to use it.
type SkillInfo struct{ Name, Description string }

// Preamble is the rules and the skills as words, for a CLI that takes neither on its command line:
// they go ahead of its first message.
func (c *Custom) Preamble() string {
	if c == nil || (c.Rules == "" && len(c.Skills) == 0) {
		return ""
	}
	var b strings.Builder
	if c.Rules != "" {
		b.WriteString("Rules for this session, from the office you work in:\n\n" + c.Rules + "\n")
	}
	if len(c.Skills) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("Skills you can use are in " + c.SkillsDir + ": when a task fits one, read its SKILL.md first.\n")
		for _, s := range c.Skills {
			b.WriteString("- " + s.Name + ": " + s.Description + "\n")
		}
	}
	return b.String()
}

// MCPServer is one MCP server, as Claude Code's mcp.json writes it: a command, or a url.
type MCPServer struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	// Type is "http" or "sse" for a url ("" for http), "stdio" or "" for a command.
	Type string `json:"type,omitempty"`
}
