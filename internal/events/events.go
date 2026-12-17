// Package events is the office's event log: what every worker did, one JSON line per event in a
// file per worker (events/<worker>.jsonl in its floor's data folder), written only at the end and
// numbered in order. Each CLI's hooks are turned into one shared vocabulary on the way in
// (Convert), so a replay or a tally reads the same events whichever CLI a worker runs. Nothing
// here is the Node office's: it has no event log, so this part is new in the Go office.
package events

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// MaxField is the most an event keeps of a tool call's arguments, or of a text, in bytes.
const MaxField = 2048

// Kind is what happened, in the log's own words whatever CLI it came from.
type Kind string

const (
	// From the office.
	Hire   Kind = "hire"   // a worker was hired: by, name, provider, text (its first prompt), status (agent or shell)
	Ask    Kind = "ask"    // someone sent it a prompt from the office: by, text
	Resume Kind = "resume" // it was started again, carrying on its session
	Exit   Kind = "exit"   // its program ended: text (the exit code)
	Home   Kind = "home"   // it was sent home
	Usage  Kind = "usage"  // what it spent since the last one: usage (a difference, to be summed)
	Guard  Kind = "guard"  // the guard's rules decided a tool call: tool, call, status (allow, ask or deny), text (why), rule, args (as changed), ok (whether its CLI could take it)

	// From its CLI's hooks.
	SessionStart  Kind = "session.start" // text: why (startup, resume, clear, compact)
	SessionEnd    Kind = "session.end"
	Prompt        Kind = "prompt"     // its CLI took a prompt: text
	ToolStart     Kind = "tool.start" // tool, call, args
	ToolEnd       Kind = "tool.end"   // tool, call, args, ok, text (the error)
	Permission    Kind = "permission" // it wants permission (or an answer): tool, args, text
	Notify        Kind = "notify"     // text: what kind of notification
	SubagentStart Kind = "subagent.start"
	SubagentStop  Kind = "subagent.stop"
	TurnEnd       Kind = "turn.end"
	TurnFail      Kind = "turn.fail" // the turn ended on an error: text
	Interrupt     Kind = "interrupt" // the turn was cut short: text
	Compact       Kind = "compact"
	StepStart     Kind = "step.start" // a model call within a turn starts (agy's PreInvocation after the first)
	StepEnd       Kind = "step.end"   // a model call is over (agy's PostInvocation)
	Status        Kind = "status"     // a CLI that reports statuses (OpenCode, Pi, dsh): status, text
	Error         Kind = "error"      // one that reports an error: status, text
	Other         Kind = "other"      // a hook the log has no word for: raw names it
)

// Event is one line of a worker's log. Fields a kind doesn't use are left out.
type Event struct {
	Seq      int64  `json:"seq"`
	At       int64  `json:"at"` // ms since 1970
	Worker   string `json:"worker"`
	Kind     Kind   `json:"kind"`
	Provider string `json:"provider,omitempty"`
	// Raw is the CLI's own name for the hook, when it came from one.
	Raw     string `json:"raw,omitempty"`
	Session string `json:"session,omitempty"`
	// Model is the model its CLI says it runs on, when the hook says (agy's modelName).
	Model string `json:"model,omitempty"`
	// Agent is set on an event from inside one of its subagents: which one, and its type.
	Agent     string `json:"agent,omitempty"`
	AgentType string `json:"agentType,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Call      string `json:"call,omitempty"`
	// Args is a tool call's arguments, secrets taken out, as JSON; past MaxField it is a JSON string
	// of the first MaxField bytes, and ArgsCut says how long it was.
	Args    json.RawMessage `json:"args,omitempty"`
	ArgsCut int             `json:"argsCut,omitempty"`
	OK      *bool           `json:"ok,omitempty"`
	Text    string          `json:"text,omitempty"`
	TextCut int             `json:"textCut,omitempty"`
	Status  string          `json:"status,omitempty"`
	Rule    string          `json:"rule,omitempty"`
	By      string          `json:"by,omitempty"`
	// Name is the worker's name, on its hire: what a replay calls it once it has gone home.
	Name  string          `json:"name,omitempty"`
	Usage *protocol.Usage `json:"usage,omitempty"`
	// Out is how long a tool's answer was, in bytes, when its hook hands the answer over (Claude
	// Code's tool_response): what the call put in the model's context.
	Out int `json:"out,omitempty"`
}

// SetArgs keeps v as the event's arguments: secrets out, cut at MaxField.
func (e *Event) SetArgs(v any) {
	if v == nil {
		return
	}
	b, err := marshal(Scrub(v))
	if err != nil {
		return
	}
	if len(b) <= MaxField {
		e.Args = b
		return
	}
	cut, _ := marshal(cutBytes(string(b), MaxField))
	e.Args, e.ArgsCut = cut, len(b)
}

// SetText keeps s as the event's text: secrets out, cut at MaxField.
func (e *Event) SetText(s string) {
	s = scrubString(s)
	if len(s) > MaxField {
		e.TextCut = len(s)
		s = cutBytes(s, MaxField)
	}
	e.Text = s
}

// cutBytes is the most of s that fits in n bytes without splitting a character.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// marshal is JSON without HTML escapes and without the trailing newline.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
