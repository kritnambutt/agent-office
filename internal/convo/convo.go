// Package convo reads a worker's conversation as a chat, for the phone (/lite): what was asked of
// it, what it answered and the tools it used on the way, in order. It reads it where the worker's
// own CLI keeps it: Claude Code's transcript (a custom --agent's too, laid out the same) or Codex's
// rollout. A CLI the office knows no transcript of is read off the worker's event log instead
// (internal/events), which has the prompts and the tool calls but not the answers.
//
// Only the end of a file is read (Tail), and only the last Keep messages come back, so a long
// session costs the same as a short one.
package convo

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kritnambutt/hive-deck/internal/events"
)

// Format is how a conversation file is laid out.
type Format string

const (
	Claude Format = "claude"
	Codex  Format = "codex"
	Log    Format = "log" // the worker's event log
)

// Roles a message can have.
const (
	You   = "you"   // a prompt someone gave it
	Agent = "agent" // what it said
	Step  = "step"  // a tool it used
	Note  = "note"  // something that happened: it finished, it wants permission, it failed
)

const (
	// Tail is how much of the end of a file is read.
	Tail = 4 << 20
	// Keep is how many messages come back, the latest.
	Keep = 300
	// MaxText is the most of one message's text that comes back, in bytes.
	MaxText = 16 << 10
)

// Message is one line of the chat.
type Message struct {
	Role string `json:"role"`
	Text string `json:"text,omitempty"`
	// Tool is the tool a step used.
	Tool string `json:"tool,omitempty"`
	// At is when, in ms since 1970 (0 when the file doesn't say).
	At int64 `json:"at,omitempty"`
	// Cut says Text was cut short at MaxText.
	Cut bool `json:"cut,omitempty"`
}

// Chat is a worker's conversation, as the phone gets it.
type Chat struct {
	Source   Format    `json:"source"`
	Messages []Message `json:"messages"`
	// Mark changes when the conversation does, so the phone can ask again only when it has.
	Mark string `json:"mark"`
}

// Read reads the conversation in file, laid out as format.
func Read(file string, format Format) (Chat, error) {
	chat := Chat{Source: format, Messages: []Message{}}
	f, err := os.Open(file)
	if err != nil {
		return chat, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return chat, err
	}
	chat.Mark = mark(st.Size(), st.ModTime())
	start := max(0, st.Size()-Tail)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return chat, err
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	first := start > 0 // the first line read from the middle of the file is only part of one
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		switch format {
		case Claude:
			chat.Messages = append(chat.Messages, claudeLine(line)...)
		case Codex:
			chat.Messages = append(chat.Messages, codexLine(line)...)
		}
	}
	if format == Codex {
		chat.Messages = codexPick(chat.Messages)
	}
	chat.Messages = last(chat.Messages)
	return chat, sc.Err()
}

// FromLog is the conversation as a worker's event log has it: the prompts, the tools and what
// happened, without the answers.
func FromLog(log []events.Event) Chat {
	chat := Chat{Source: Log, Messages: []Message{}}
	prompts := false
	for _, e := range log {
		prompts = prompts || e.Kind == events.Prompt
	}
	for _, e := range log {
		var m Message
		switch e.Kind {
		case events.Prompt:
			m = Message{Role: You, Text: e.Text}
		case events.Ask, events.Hire:
			if prompts || strings.TrimSpace(e.Text) == "" {
				continue // its CLI's own word for the same prompt comes too
			}
			m = Message{Role: You, Text: e.Text}
		case events.ToolStart:
			if e.Agent != "" {
				continue // one of its subagents'
			}
			m = Message{Role: Step, Tool: e.Tool, Text: summary(e.Tool, e.Args)}
		case events.Permission:
			m = Message{Role: Note, Text: strings.TrimSpace("Wants permission: " + e.Tool + " " + summary(e.Tool, e.Args))}
		case events.TurnEnd:
			m = Message{Role: Note, Text: "Finished"}
		case events.TurnFail, events.Error:
			m = Message{Role: Note, Text: strings.TrimSpace("Stopped on an error: " + e.Text)}
		case events.Interrupt:
			m = Message{Role: Note, Text: "Interrupted"}
		default:
			continue
		}
		m.At = e.At
		chat.Messages = append(chat.Messages, clip(m))
	}
	if n := len(log); n > 0 {
		chat.Mark = "log-" + itoa(log[n-1].Seq)
	}
	chat.Messages = last(chat.Messages)
	return chat
}

// --- Claude Code ----------------------------------------------------------------------------------

type claudeEntry struct {
	Type        string `json:"type"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Timestamp   string `json:"timestamp"`
	Message     struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func claudeLine(line []byte) []Message {
	var e claudeEntry
	if json.Unmarshal(line, &e) != nil || e.IsMeta || e.IsSidechain || (e.Type != "user" && e.Type != "assistant") {
		return nil
	}
	at := stamp(e.Timestamp)
	var blocks []block
	var text string
	if json.Unmarshal(e.Message.Content, &text) == nil {
		blocks = []block{{Type: "text", Text: text}}
	} else if json.Unmarshal(e.Message.Content, &blocks) != nil {
		return nil
	}
	var out []Message
	for _, b := range blocks {
		switch {
		case b.Type == "text" && e.Type == "user":
			if t := userText(b.Text); t != "" {
				out = append(out, clip(Message{Role: You, Text: t, At: at}))
			}
		case b.Type == "image" && e.Type == "user":
			out = append(out, Message{Role: You, Text: "🖼 A picture", At: at})
		case b.Type == "text" && e.Type == "assistant":
			if t := strings.TrimSpace(b.Text); t != "" {
				out = append(out, clip(Message{Role: Agent, Text: t, At: at}))
			}
		case b.Type == "tool_use":
			out = append(out, clip(Message{Role: Step, Tool: b.Name, Text: summary(b.Name, b.Input), At: at}))
		}
	}
	return out
}

// userText is what someone typed, or "" for what its CLI put in their turn itself: a slash
// command's own lines, a reminder, the output of a command run from the prompt.
func userText(s string) string {
	s = strings.TrimSpace(s)
	for _, p := range []string{"<command-", "<local-command-", "<system-reminder>", "<user-prompt-submit-hook>", "Caveat: The messages below", "[Request interrupted"} {
		if strings.HasPrefix(s, p) {
			return ""
		}
	}
	return s
}

// --- Codex ----------------------------------------------------------------------------------------

type codexEntry struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type      string `json:"type"`
		Role      string `json:"role"`
		Message   string `json:"message"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		Input     string `json:"input"`
		Content   []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Action json.RawMessage `json:"action"`
	} `json:"payload"`
}

// Codex logs what was said twice: as the model's input and output (response_item message) and as
// the events its app shows (event_msg user_message, agent_message). The events are what a person
// typed and read, so they're used, and the items only when there are none. A message read from an
// item is marked with a Tool of "item" until codexPick sorts them out.
const codexItem = "\x00item"

func codexLine(line []byte) []Message {
	var e codexEntry
	if json.Unmarshal(line, &e) != nil {
		return nil
	}
	at := stamp(e.Timestamp)
	p := e.Payload
	switch {
	case e.Type == "event_msg" && p.Type == "user_message":
		if t := userText(p.Message); t != "" {
			return []Message{clip(Message{Role: You, Text: t, At: at})}
		}
	case e.Type == "event_msg" && p.Type == "agent_message":
		if t := strings.TrimSpace(p.Message); t != "" {
			return []Message{clip(Message{Role: Agent, Text: t, At: at})}
		}
	case e.Type == "response_item" && p.Type == "message" && (p.Role == "user" || p.Role == "assistant"):
		var out []Message
		for _, c := range p.Content {
			t := strings.TrimSpace(c.Text)
			if p.Role == "user" {
				t = userText(t)
				if strings.HasPrefix(t, "<") { // its environment and instructions, put in as the user's
					t = ""
				}
			}
			if t == "" {
				continue
			}
			role := You
			if p.Role == "assistant" {
				role = Agent
			}
			out = append(out, clip(Message{Role: role, Text: t, At: at, Tool: codexItem}))
		}
		return out
	case e.Type == "response_item" && (p.Type == "function_call" || p.Type == "custom_tool_call"):
		args := json.RawMessage(p.Arguments)
		if p.Type == "custom_tool_call" {
			args, _ = json.Marshal(map[string]string{"input": p.Input})
		}
		return []Message{clip(Message{Role: Step, Tool: p.Name, Text: summary(p.Name, args), At: at})}
	case e.Type == "response_item" && p.Type == "local_shell_call":
		return []Message{clip(Message{Role: Step, Tool: "shell", Text: summary("shell", p.Action), At: at})}
	}
	return nil
}

func codexPick(all []Message) []Message {
	said := false
	for _, m := range all {
		said = said || ((m.Role == You || m.Role == Agent) && m.Tool != codexItem)
	}
	out := all[:0]
	for _, m := range all {
		if m.Tool == codexItem {
			if said {
				continue
			}
			m.Tool = ""
		}
		out = append(out, m)
	}
	return out
}

// --- What a tool was given ------------------------------------------------------------------------

// summary is the part of a tool call's arguments that says what it did: the command, the file, the
// search, the address. "" when there's nothing short to say.
func summary(tool string, args json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(args, &s) == nil { // arguments as a JSON string (Codex's, or a log's cut ones)
		var inner map[string]any
		if json.Unmarshal([]byte(s), &inner) == nil {
			return pick(inner)
		}
		return firstLine(s)
	}
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return ""
	}
	return pick(m)
}

func pick(m map[string]any) string {
	for _, k := range []string{"command", "cmd", "file_path", "path", "notebook_path", "pattern", "query", "url", "description", "prompt", "input"} {
		switch v := m[k].(type) {
		case string:
			if t := firstLine(v); t != "" {
				return t
			}
		case []any: // Codex's shell takes ["bash", "-lc", "…"]
			parts := make([]string, 0, len(v))
			for _, p := range v {
				if s, ok := p.(string); ok {
					parts = append(parts, s)
				}
			}
			if len(parts) > 2 && (parts[0] == "bash" || parts[0] == "zsh" || parts[0] == "sh") && strings.HasPrefix(parts[1], "-") {
				parts = parts[2:]
			}
			if t := firstLine(strings.Join(parts, " ")); t != "" {
				return t
			}
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i]) + " …"
	}
	if len(s) > 200 {
		s = cut(s, 200) + "…"
	}
	return s
}

// --- Bits -----------------------------------------------------------------------------------------

func clip(m Message) Message {
	if len(m.Text) > MaxText {
		m.Text, m.Cut = cut(m.Text, MaxText), true
	}
	return m
}

// cut is s cut to at most n bytes, on a whole character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func last(ms []Message) []Message {
	if len(ms) > Keep {
		return ms[len(ms)-Keep:]
	}
	return ms
}

func stamp(s string) int64 {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UnixMilli()
	}
	return 0
}

func mark(size int64, mod time.Time) string { return itoa(size) + "-" + itoa(mod.UnixNano()) }

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
