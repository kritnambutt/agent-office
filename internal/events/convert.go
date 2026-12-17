package events

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// maxID is the longest session, subagent, tool or call id the log keeps; a longer one is left out.
const maxID = 200

// Convert turns a hook a worker's CLI posted on its route (claude, codex, cursor, antigravity,
// grok, muse, opencode, pi) into the log's events, without their seq, time or worker. Each CLI
// names the same things differently (session_id, sessionId, conversationId; tool_name, toolName,
// toolCall.name…); the log has one name for each. A hook it has no word for is kept as Other, with
// its own name.
func Convert(route, event string, payload any) []Event {
	p, _ := payload.(map[string]any)
	name := event
	if n := str(p, "hook_event_name", "hookEventName"); n != "" {
		name = n
	}
	e := Event{Provider: route}
	switch route {
	case "opencode", "pi":
		// Their plugins report statuses rather than hooks.
		e.Raw = str(p, "type")
		statusEvent(&e, p)
	default:
		e.Raw = name
		e.Kind = hookKind(name)
		hookEvent(&e, p)
	}
	return []Event{e}
}

func hookKind(name string) Kind {
	switch strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(name)) {
	case "sessionstart":
		return SessionStart
	case "sessionend":
		return SessionEnd
	case "userpromptsubmit", "beforesubmitprompt", "preinvocation":
		return Prompt
	case "postinvocation":
		return StepEnd
	case "pretooluse":
		return ToolStart
	case "posttooluse", "posttoolusefailure":
		return ToolEnd
	case "permissionrequest":
		return Permission
	case "notification":
		return Notify
	case "subagentstart":
		return SubagentStart
	case "subagentstop":
		return SubagentStop
	case "stop":
		return TurnEnd
	case "stopfailure":
		return TurnFail
	case "stopcancelled", "interrupt":
		return Interrupt
	case "precompact":
		return Compact
	}
	return Other
}

func hookEvent(e *Event, p map[string]any) {
	if p == nil {
		return
	}
	e.Session = id(p, "session_id", "sessionId", "conversation_id", "conversationId")
	// From inside a subagent: Antigravity's has a conversation of its own under the root one, Muse's
	// a session under its parent's; Claude Code's and Codex's name it.
	if root := id(p, "rootConversationId", "parent_session_id", "parentSessionId"); root != "" && root != e.Session {
		e.Agent, e.Session = e.Session, root
	}
	if a := id(p, "agent_id", "agentId", "subagent_id"); a != "" {
		e.Agent = a
	}
	e.AgentType = id(p, "agent_type", "agentType", "subagentType", "subagent_type")
	e.Model = id(p, "modelName", "model")
	// agy runs PreInvocation before every model call: only a turn's first is its prompt.
	if n, ok := p["invocationNum"].(float64); ok && n != 0 && e.Kind == Prompt {
		e.Kind = StepStart
	}
	call, _ := p["toolCall"].(map[string]any)
	e.Tool = id(p, "tool_name", "toolName", "tool")
	if e.Tool == "" {
		e.Tool = id(call, "name")
	}
	e.Call = id(p, "tool_use_id", "toolUseId")
	if e.Call == "" {
		e.Call = id(call, "id")
	}
	if args, ok := p["tool_input"]; ok {
		e.SetArgs(args)
	} else if args, ok := p["toolInput"]; ok {
		e.SetArgs(args)
	} else if args, ok := call["args"]; ok {
		e.SetArgs(args)
	}
	switch e.Kind {
	case SessionStart:
		e.SetText(str(p, "source"))
	case Prompt:
		e.SetText(str(p, "prompt", "lastUserInput"))
	case ToolEnd:
		failed := strings.HasSuffix(strings.ToLower(e.Raw), "failure") || p["error"] != nil
		ok := !failed
		e.OK = &ok
		if p["is_interrupt"] == true {
			e.SetText("interrupted")
		} else {
			e.SetText(text(p["error"]))
		}
		e.Out = outSize(p["tool_response"])
	case Permission:
		e.SetText(str(p, "message"))
	case Notify:
		e.SetText(str(p, "notification_type", "notificationType", "message"))
	case TurnFail, Interrupt:
		e.SetText(str(p, "reason", "error"))
	}
}

func statusEvent(e *Event, p map[string]any) {
	e.Session = id(p, "sessionId", "session_id")
	e.Status = id(p, "status")
	switch e.Raw {
	case "session":
		e.Kind = Status
	case "prompt":
		e.Kind = Prompt
		e.SetText(str(p, "prompt"))
	case "tool":
		e.Kind = ToolStart
		e.Tool = id(p, "tool")
	case "permission", "question":
		e.Kind = Permission
		e.SetText(str(p, "detail"))
	case "error":
		e.Kind = Error
		e.SetText(str(p, "detail"))
	case "usage":
		e.Kind = Usage
		if raw, err := json.Marshal(p["usage"]); err == nil {
			var u protocol.Usage
			if json.Unmarshal(raw, &u) == nil && u.Input >= 0 && u.Output >= 0 {
				e.Usage = &u
			}
		}
	default:
		e.Kind = Other
	}
}

// str is the first of keys that is a string with something in it, trimmed.
func str(p map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := p[k].(string); ok {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
	}
	return ""
}

// id is str for an id: one too long to be one, or with control characters in it, is left out.
func id(p map[string]any, keys ...string) string {
	s := str(p, keys...)
	if len(s) > maxID || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	return s
}

// text is an error as text, whatever shape it came in.
// outSize is how long a tool's answer is: a shell's stdout and stderr, or the whole of it.
func outSize(v any) int {
	switch t := v.(type) {
	case nil:
		return 0
	case string:
		return len(t)
	case map[string]any:
		if out, ok := t["stdout"].(string); ok {
			errOut, _ := t["stderr"].(string)
			return len(out) + len(errOut)
		}
	}
	b, _ := marshal(v)
	return len(b)
}

func text(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	}
	b, _ := marshal(v)
	return string(b)
}
