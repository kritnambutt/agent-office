package workers

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/actions"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// Claude Code's hook route, /hooks/claude: each hook event from the settings file the office writes
// (src/server/providers/claude.ts). A custom --agent that speaks Claude Code's hooks reports here too.

// spawns is the tool that spawns a subagent ("Agent"; "Task" before that).
var spawns = regexp.MustCompile(`^(?:Agent|Task)$`)

// describeTool is a tool call as its card says it: the tool, and what it's on.
func describeTool(payload any) string {
	name := jget(payload, "tool_name")
	if name == nil {
		name = "tool"
	}
	input := jget(payload, "tool_input")
	var detail any
	for _, k := range []string{"command", "file_path", "pattern", "url", "description"} {
		if detail = jget(input, k); detail != nil {
			break
		}
	}
	if truthy(detail) {
		return truncate(jsString(name)+": "+jsString(detail), 80)
	}
	return truncate(jsString(name), 80)
}

// toolOutput is what a finished tool call printed, and why it failed when it did.
func toolOutput(payload any) string {
	res := jget(payload, "tool_response")
	var parts []string
	for _, v := range []any{jget(payload, "error"), res, jget(res, "stdout"), jget(res, "stderr")} {
		if s, ok := v.(string); ok {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

// noteOutcome: a tool call finished. Tests or a build that failed again (by exit code, or by the
// summary it printed when the exit code was piped away) and the worker puts its head in its hands,
// until its next tool call; a passing run ends the streak.
func noteOutcome(h handle, payload any, failed bool) {
	if truthy(jget(payload, "is_interrupt")) || actions.Tool(jget(payload, "tool_name"), jget(payload, "tool_input")) != "test" {
		return
	}
	streak := h.FailStreak()
	if !failed && !actions.OutputFailed(toolOutput(payload)) {
		*streak = 0
		return
	}
	*streak++
	info := h.Info()
	if *streak < actions.FailsToDespair || (info.Action != nil && *info.Action == "failing") {
		return
	}
	info.Action = ptr(protocol.WorkerAction("failing"))
	h.Emit()
}

// insideSubagent takes a hook event from inside a subagent: it starting or stopping, or a tool call
// of its own, which goes on that subagent rather than on the worker's card. True when it was all the
// subagent's; a permission prompt or a question there still stops the worker itself (false).
func insideSubagent(h handle, event string, payload any, id, typ string) bool {
	info, in, now := h.Info(), h.Inside(), h.Now()
	switch {
	case event == "SubagentStart":
		in.subagentStarted(info, id, typ, "", now)
	case event == "SubagentStop":
		subagentStopped(info, id, now)
	case event == "PreToolUse" && jget(payload, "tool_name") != "AskUserQuestion":
		in.subagentTool(info, id, typ, describeTool(payload), now)
	case event == "PostToolUseFailure" && !truthy(jget(payload, "is_interrupt")):
		noteInside(info, "tool", describeTool(payload)+" ✗", now, id, ptr(false))
	case event != "PostToolUse":
		return false
	}
	// A tool call of its subagent's is still the worker at work, and one that ended had its answer.
	if event == "PreToolUse" && info.Status != "working" && info.Status != "needs_input" {
		h.SetStatus("working")
	} else if strings.HasPrefix(event, "PostToolUse") {
		answered(h, h.Now())
	}
	h.Emit()
	return true
}

// claudeHook takes a Claude Code hook event. Any session id or transcript it names is the worker's
// now, and a malformed payload still counts as the event. The trust and login screens are also read
// off its screen, so only a prompt or its session starting clears bootBlocked here.
func claudeHook(h handle, event string, payload any) bool {
	info := h.Info()
	now := h.Now()
	if id, ok := jget(payload, "session_id").(string); ok && id != "" && (info.SessionId == nil || id != *info.SessionId) {
		info.SessionId = &id
		h.Persist()
	}
	if t, ok := jget(payload, "transcript_path").(string); ok && t != h.Transcript() {
		h.SetTranscript(t)
		h.Persist()
	}
	h.ScheduleScan()
	// From inside one of its subagents (a hook there names it): that one's doing, not the worker's own.
	if id, ok := jget(payload, "agent_id").(string); ok && id != "" {
		typ := jget(payload, "agent_type")
		if typ == nil {
			typ = ""
		}
		if insideSubagent(h, event, payload, id, jsString(typ)) {
			return true
		}
	}
	switch event {
	case "SessionStart":
		if jget(payload, "source") != "compact" {
			h.Inside().clear(info)
		}
		if jget(payload, "source") == "clear" {
			h.ClearTask()
			*h.FailStreak() = 0
		}
		if info.Status == "starting" || (*h.BootBlocked() && info.Status == "needs_input") {
			*h.BootBlocked() = false
			h.SetStatus("idle")
		}
	case "UserPromptSubmit":
		*h.BootBlocked() = false
		info.Action = nil
		if p, ok := jget(payload, "prompt").(string); ok {
			a := truncate(p, 80)
			info.Activity = &a
			h.NotePrompt(p)
		}
		if info.Status != "working" {
			h.SetStatus("working")
		} else {
			h.Emit()
		}
	case "PreToolUse":
		if jget(payload, "tool_name") == "AskUserQuestion" {
			h.SetStatus("needs_input")
			break
		}
		a := describeTool(payload)
		info.Activity = &a
		noteInside(info, "tool", a, now, "", nil)
		tool, input := jget(payload, "tool_name"), jget(payload, "tool_input")
		if spawns.MatchString(orEmpty(tool)) {
			typ := jget(input, "subagent_type")
			if typ == nil {
				typ = "general-purpose"
			}
			task := jget(input, "description")
			if task == nil {
				task = jget(input, "prompt")
			}
			if task == nil {
				task = ""
			}
			h.Inside().subagentAsked(jsString(typ), jsString(task))
		}
		setAction(info, tool, input)
		h.NoteTool(a)
		if info.Status != "working" {
			h.SetStatus("working")
		} else {
			h.Emit()
		}
	case "PostToolUse", "PostToolUseFailure":
		if event == "PostToolUseFailure" && !truthy(jget(payload, "is_interrupt")) {
			noteInside(info, "tool", describeTool(payload)+" ✗", now, "", ptr(false))
		}
		noteOutcome(h, payload, event == "PostToolUseFailure")
		// It opened a pull request itself (`gh pr create`): that one is its own.
		h.NotePr(jget(jget(payload, "tool_input"), "command"), toolOutput(payload))
		answered(h, now)
	case "PermissionRequest":
		wantsPermission(h, describeTool(payload))
	case "Notification":
		notified(h, jget(payload, "notification_type"), now)
	case "Stop":
		h.SetStatus("done")
	}
	return true
}

// jget is v[key] for a JSON object v (as encoding/json decodes one into any), nil for anything
// else: what v?.key is in JavaScript, null and missing alike.
func jget(v any, key string) any {
	if m, ok := v.(map[string]any); ok {
		return m[key]
	}
	return nil
}

// jhas says whether a JSON object v has key, even as null.
func jhas(v any, key string) bool {
	m, ok := v.(map[string]any)
	if ok {
		_, ok = m[key]
	}
	return ok
}

// field is the first of keys v has (null counts), as Grok's and Muse's payloads spell them either way.
func field(v any, keys ...string) any {
	for _, k := range keys {
		if jhas(v, k) {
			return jget(v, k)
		}
	}
	return nil
}

// truthy is what JavaScript takes for true.
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	}
	return true
}

// jsString is String(v) in JavaScript, for a JSON value.
func jsString(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e21 {
			return strconv.FormatFloat(t, 'f', -1, 64)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			if e != nil {
				parts[i] = jsString(e)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

// orEmpty is v ?? ” as a pattern tests it.
func orEmpty(v any) string {
	if v == nil {
		return ""
	}
	return jsString(v)
}

func ptr[T any](v T) *T { return &v }
