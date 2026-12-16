package workers

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/kritnambutt/agent-office/internal/usage"
)

// The hook routes of the providers whose hooks the office compacts itself (src/server/codex.ts,
// cursor.ts, antigravity.ts, grok.ts, muse.ts, opencode.ts and pi.ts, with their adapters in
// src/server/providers/): each payload is checked and cut down to the few fields the office uses,
// then run through reduceLifecycle or reduceStatus.

const (
	maxID   = 160
	maxText = 20_000
)

// bounded is a payload's string, trimmed, when there's something in it no longer than max.
func bounded(v any, max int) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = jsTrim(s)
	return s, s != "" && units(s) <= max
}

// clipText is a payload's string, trimmed and cut to max, when there's something in it.
func clipText(v any, max int) (string, bool) {
	s, ok := v.(string)
	if !ok || jsTrim(s) == "" {
		return "", false
	}
	return cutUnits(jsTrim(s), max), true
}

func hasText(v any) bool {
	s, ok := v.(string)
	return ok && jsTrim(s) != ""
}

func isRecord(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

// --- Codex ----------------------------------------------------------------------------------------

var codexEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop", "Interrupt", "SubagentStart", "SubagentStop"}

// codexReport is a Codex hook event, compacted.
type codexReport struct {
	report
	// Set on an event from inside a subagent: which one, and its type or profile.
	agentID, agentType string
	hasAgentType       bool
	transcriptPath     string
}

func normalizeCodexHook(event string, payload any) (codexReport, bool) {
	var r codexReport
	if !slices.Contains(codexEvents, event) || !isRecord(payload) {
		return r, false
	}
	id, ok := bounded(jget(payload, "session_id"), maxID)
	if !ok {
		return r, false
	}
	r.sessionID, r.event = id, event
	if hasText(jget(payload, "agent_id")) || hasText(jget(payload, "agent_type")) || strings.HasPrefix(event, "Subagent") {
		// An id is what tells one subagent from another: without one there's nothing to show.
		agent, ok := bounded(jget(payload, "agent_id"), maxID)
		if !ok {
			return r, false
		}
		r.agentID = agent
		r.agentType, r.hasAgentType = bounded(jget(payload, "agent_type"), maxID)
	}
	if t, ok := bounded(jget(payload, "transcript_path"), 4096); ok {
		r.transcriptPath = t
	}
	switch event {
	case "SessionStart":
		r.source, _ = bounded(jget(payload, "source"), maxID)
	case "UserPromptSubmit":
		r.prompt, _ = bounded(jget(payload, "prompt"), maxText)
	case "PreToolUse", "PostToolUse", "PermissionRequest":
		r.tool, r.hasTool = bounded(jget(payload, "tool_name"), maxID)
		r.toolUseID, _ = bounded(jget(payload, "tool_use_id"), maxID)
	}
	return r, true
}

// codexState is what the office keeps of a Codex worker's session.
type codexState struct {
	// transcript is its root session's rollout, as its hooks name it; home is where Codex logs its
	// sessions, and reader reads its token counts off the rollout (usage.go).
	transcript string
	home       string
	reader     usage.CodexReader
	// Its tool calls in flight, in the order they started, and which of them wait on the person.
	toolIDs   []string
	toolNames map[string]string
	pending   map[string]bool
	// permissionUnknown: it asked for a permission no call in flight can be told to be.
	permissionUnknown bool
}

func newCodexState() *codexState {
	return &codexState{toolNames: map[string]string{}, pending: map[string]bool{}}
}

var codexAsks = regexp.MustCompile(`(?:^|[.])(?:AskUserQuestion|request_user_input)$`)

// Codex's hooks never say a question was answered, so its tool calls are followed one by one (see toolTracker).
func (s *codexState) clear() {
	s.toolIDs, s.toolNames, s.pending = nil, map[string]string{}, map[string]bool{}
	s.permissionUnknown = false
}

func (s *codexState) started(tool, id string) {
	if id != "" && len(s.toolIDs) < 256 {
		if _, known := s.toolNames[id]; !known {
			s.toolIDs = append(s.toolIDs, id)
		}
		s.toolNames[id] = tool
	}
	if codexAsks.MatchString(tool) {
		if id != "" {
			s.pending[id] = true
		} else {
			s.permissionUnknown = true
		}
	}
}

func (s *codexState) permission(tool string) {
	// PermissionRequest has no tool_use_id: every matching call in flight stays pending, so an
	// unrelated parallel tool can't dismiss the prompt.
	found := false
	for _, id := range s.toolIDs {
		if tool != "" && s.toolNames[id] == tool {
			s.pending[id] = true
			found = true
		}
	}
	if !found {
		s.permissionUnknown = true
	}
}

func (s *codexState) finished(id string) {
	if id != "" {
		if _, known := s.toolNames[id]; known {
			delete(s.toolNames, id)
			s.toolIDs = slices.DeleteFunc(s.toolIDs, func(x string) bool { return x == id })
		}
		delete(s.pending, id)
	}
	if len(s.toolIDs) == 0 {
		s.permissionUnknown = false
	}
}

func (s *codexState) waiting() bool { return len(s.pending) > 0 || s.permissionUnknown }

func codexHook(h handle, event string, payload any) bool {
	r, ok := normalizeCodexHook(event, payload)
	if !ok {
		return false
	}
	info := h.Info()
	// From inside a subagent: it goes around the worker's desk, and the root's own state is left alone.
	if r.agentID != "" {
		if info.SessionId != nil && *info.SessionId != "" && *info.SessionId != r.sessionID {
			return false
		}
		typ := "agent"
		if r.hasAgentType {
			typ = r.agentType
		}
		in, now := h.Inside(), h.Now()
		switch r.event {
		case "SubagentStart":
			in.subagentStarted(info, r.agentID, typ, "", now)
		case "SubagentStop":
			subagentStopped(info, r.agentID, now)
		case "PreToolUse":
			tool := "tool"
			if r.hasTool {
				tool = r.tool
			}
			in.subagentTool(info, r.agentID, typ, tool, now)
		}
		h.Emit()
		return true
	}
	s := h.State().(*codexState)
	return reduceLifecycle(h, r.report, lifecycleOptions{
		onSessionSwitch: func() {
			info.Usage = nil
			s.transcript = ""
			h.Keep("codexTranscript", nil)
		},
		onReport: func() {
			if r.transcriptPath != "" {
				s.transcript = r.transcriptPath
				h.Keep("codexTranscript", r.transcriptPath)
			}
			h.ScheduleScan()
		},
		tools: s,
	})
}

// --- Cursor ---------------------------------------------------------------------------------------

var cursorEvents = map[string]string{
	"sessionStart":       "SessionStart",
	"beforeSubmitPrompt": "UserPromptSubmit",
	"preToolUse":         "PreToolUse",
	"postToolUse":        "PostToolUse",
	"postToolUseFailure": "PostToolUseFailure",
	"stop":               "Stop",
}

var (
	// chatID: a chat id goes back on the command line (`--resume=<id>`), so it's never taken as anything but an id.
	chatID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	// cursorChild are what mark a payload as a subagent's or a cloud agent's rather than the desk's own.
	cursorChild = []string{"subagent_id", "subagent_type", "parent_conversation_id", "agent_id", "agent_type"}
)

func normalizeCursorHook(event string, payload any) (report, bool) {
	var r report
	name, known := cursorEvents[event]
	if !known || !isRecord(payload) {
		return r, false
	}
	if slices.ContainsFunc(cursorChild, func(k string) bool { return hasText(jget(payload, k)) }) || jget(payload, "is_background_agent") == true {
		return r, false
	}
	id := jget(payload, "conversation_id")
	if id == nil {
		id = jget(payload, "session_id")
	}
	sid, ok := id.(string)
	if !ok || !chatID.MatchString(sid) {
		return r, false
	}
	r.sessionID, r.event = sid, name
	switch event {
	case "beforeSubmitPrompt":
		r.prompt, _ = bounded(jget(payload, "prompt"), maxText)
	case "preToolUse", "postToolUse", "postToolUseFailure":
		r.tool, r.hasTool = bounded(jget(payload, "tool_name"), maxID)
		r.toolUseID, _ = bounded(jget(payload, "tool_use_id"), maxID)
	}
	return r, true
}

func cursorHook(h handle, event string, payload any) bool {
	r, ok := normalizeCursorHook(event, payload)
	if !ok {
		return false
	}
	// A chat started over inside the terminal fires no sessionStart: its first prompt is the first the office hears of it.
	if info := h.Info(); r.event == "UserPromptSubmit" && info.SessionId != nil && *info.SessionId != "" && *info.SessionId != r.sessionID {
		reduceLifecycle(h, report{sessionID: r.sessionID, event: "SessionStart", source: "clear"}, lifecycleOptions{})
	}
	return reduceLifecycle(h, r, lifecycleOptions{})
}

// --- Antigravity ----------------------------------------------------------------------------------

var antigravityEvents = []string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "Stop"}

// antigravityReport is an Antigravity hook event, compacted.
type antigravityReport struct {
	report
	// subagent is set on an event from a subagent's own conversation: that conversation's id.
	subagent string
	// command is a shell command it runs, for telling a test run from a read.
	command string
	// spawn: the tool call spawns a subagent, with this role and task.
	spawn                bool
	spawnType, spawnTask string
}

func normalizeAntigravityHook(event string, payload any) (antigravityReport, bool) {
	var r antigravityReport
	if !slices.Contains(antigravityEvents, event) || !isRecord(payload) {
		return r, false
	}
	conversation, ok := bounded(jget(payload, "conversationId"), maxID)
	if !ok {
		return r, false
	}
	sid, ok := bounded(jget(payload, "rootConversationId"), maxID)
	if !ok {
		sid = conversation
	}
	r.sessionID = sid
	if sid != conversation {
		r.subagent = conversation
	}
	if event == "PreInvocation" {
		// Only a turn's first model call is someone's prompt, and a subagent's prompt is its parent's doing.
		if jget(payload, "invocationNum") != 0.0 || r.subagent != "" {
			return r, false
		}
		r.event = "UserPromptSubmit"
		r.prompt, _ = clipText(jget(payload, "lastUserInput"), maxText)
		return r, true
	}
	r.event = event
	if event == "SessionStart" || event == "Stop" {
		return r, true
	}
	call := jget(payload, "toolCall")
	if !isRecord(call) {
		call = nil
	}
	args := jget(call, "args")
	if !isRecord(args) {
		args = nil
	}
	r.tool, r.hasTool = bounded(jget(call, "name"), maxID)
	var what string
	var hasWhat bool
	for _, k := range []string{"toolSummary", "CommandLine", "Path", "Query", "Url"} {
		if what, hasWhat = clipText(jget(args, k), 200); hasWhat {
			break
		}
	}
	if event == "PostToolUse" {
		if _, failed := clipText(jget(payload, "error"), 1); failed {
			r.event = "PostToolUseFailure"
		}
	}
	if r.hasTool {
		r.detail, r.hasDetail = r.tool, true
		if hasWhat {
			r.detail = r.tool + ": " + what
		}
	}
	r.command, _ = clipText(jget(args, "CommandLine"), 2000)
	r.toolUseID, _ = bounded(jget(call, "id"), maxID)
	if r.hasTool && r.tool == "invoke_subagent" {
		r.spawn = true
		var ok bool
		if r.spawnType, ok = clipText(jget(args, "Role"), 40); !ok {
			if r.spawnType, ok = clipText(jget(args, "TypeName"), 40); !ok {
				r.spawnType = "subagent"
			}
		}
		r.spawnTask, _ = clipText(jget(args, "Prompt"), 200)
	}
	return r, true
}

func antigravityHook(h handle, event string, payload any) bool {
	r, ok := normalizeAntigravityHook(event, payload)
	if !ok {
		return false
	}
	info, in := h.Info(), h.Inside()
	detail := "tool"
	if r.hasDetail {
		detail = r.detail
	}
	// From a subagent's own conversation: it's shown around the desk, and the worker's own status is left alone.
	if r.subagent != "" {
		if info.SessionId == nil || *info.SessionId != r.sessionID {
			return false
		}
		now := h.Now()
		switch r.event {
		case "SessionStart":
			in.subagentStarted(info, r.subagent, "", "", now)
		case "Stop":
			subagentStopped(info, r.subagent, now)
		case "PreToolUse":
			in.subagentTool(info, r.subagent, "", detail, now)
		case "PostToolUseFailure":
			noteInside(info, "tool", detail+" ✗", now, r.subagent, ptr(false))
		}
		h.Emit()
		return true
	}
	// A conversation started over inside the terminal: its first prompt may be the first the office hears of it.
	if r.event == "UserPromptSubmit" && info.SessionId != nil && *info.SessionId != "" && *info.SessionId != r.sessionID {
		reduceLifecycle(h, report{sessionID: r.sessionID, event: "SessionStart", source: "clear"}, lifecycleOptions{})
	}
	if r.event == "PreToolUse" && r.spawn {
		in.subagentAsked(r.spawnType, r.spawnTask)
	}
	if r.event == "PostToolUseFailure" {
		noteInside(info, "tool", detail+" ✗", h.Now(), "", ptr(false))
	}
	if r.command != "" {
		r.input = map[string]any{"command": r.command}
	}
	return reduceLifecycle(h, r.report, lifecycleOptions{})
}

// --- Grok and Muse --------------------------------------------------------------------------------

var (
	grokEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Notification", "Stop", "StopFailure", "StopCancelled"}
	museEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "Notification", "PermissionRequest", "Stop", "StopFailure"}
)

func normalizeGrokHook(event string, payload any) (report, bool) {
	var r report
	if !slices.Contains(grokEvents, event) || !isRecord(payload) {
		return r, false
	}
	if hasText(field(payload, "subagentType", "subagent_type", "agent_id", "agent_type")) {
		return r, false
	}
	sid, ok := bounded(field(payload, "sessionId", "session_id"), maxID)
	if !ok {
		return r, false
	}
	r.sessionID, r.event = sid, event
	switch event {
	case "SessionStart":
		r.source, _ = bounded(field(payload, "source"), maxID)
	case "UserPromptSubmit":
		r.prompt, _ = bounded(field(payload, "prompt"), maxText)
	case "PreToolUse", "PostToolUse":
		r.tool, r.hasTool = bounded(field(payload, "toolName", "tool_name"), maxID)
		r.toolUseID, _ = bounded(field(payload, "toolUseId", "tool_use_id"), maxID)
	case "Notification":
		if t, ok := bounded(field(payload, "notificationType", "notification_type"), maxID); ok {
			r.notificationType = t
		}
	}
	return r, true
}

func normalizeMuseHook(event string, payload any) (report, bool) {
	var r report
	if !isRecord(payload) {
		return r, false
	}
	name := event
	if !slices.Contains(museEvents, name) {
		name, _ = bounded(field(payload, "hook_event_name", "hookEventName"), maxID)
	}
	if !slices.Contains(museEvents, name) {
		return r, false
	}
	if hasText(field(payload, "subagentType", "subagent_type", "agent_id", "agent_type", "parent_session_id", "parent_session")) {
		return r, false
	}
	sid, ok := bounded(field(payload, "sessionId", "session_id"), maxID)
	if !ok {
		return r, false
	}
	r.sessionID, r.event = sid, name
	switch name {
	case "SessionStart":
		r.source, _ = bounded(field(payload, "source"), maxID)
	case "UserPromptSubmit":
		r.prompt, _ = bounded(field(payload, "prompt"), maxText)
	case "PreToolUse", "PostToolUse", "PostToolUseFailure", "PermissionRequest":
		r.tool, r.hasTool = bounded(field(payload, "toolName", "tool_name", "tool"), maxID)
		r.toolUseID, _ = bounded(field(payload, "toolUseId", "tool_use_id"), maxID)
	case "Notification":
		if t, ok := bounded(field(payload, "notificationType", "notification_type"), maxID); ok {
			r.notificationType = t
		}
	}
	return r, true
}

func lifecycleHook(normalize func(string, any) (report, bool)) func(handle, string, any) bool {
	return func(h handle, event string, payload any) bool {
		r, ok := normalize(event, payload)
		return ok && reduceLifecycle(h, r, lifecycleOptions{})
	}
}

// --- OpenCode and Pi ------------------------------------------------------------------------------

// stringOrMissing: a status event's optional text is a string when it's there at all.
func stringOrMissing(v any, key string) (string, bool) {
	if !jhas(v, key) {
		return "", true
	}
	s, ok := jget(v, key).(string)
	return s, ok
}

func openCodeHook(h handle, _ string, payload any) bool {
	info := h.Info()
	if jget(payload, "type") == "usage" {
		raw, _ := json.Marshal(jget(payload, "usage"))
		usage := reportedUsage(raw)
		if usage == nil || info.SessionId == nil || *info.SessionId == "" || jget(payload, "sessionId") != *info.SessionId {
			return false
		}
		// Full snapshots replace previous totals. They never move its status.
		info.Usage = usage
		h.Emit()
		h.Persist()
		return true
	}
	if !isRecord(payload) {
		return false
	}
	var e statusEvent
	var ok bool
	e.typ, _ = jget(payload, "type").(string)
	e.sessionID, _ = jget(payload, "sessionId").(string)
	e.status, _ = jget(payload, "status").(string)
	if !slices.Contains([]string{"session", "prompt", "tool", "permission", "question", "error"}, e.typ) || e.sessionID == "" ||
		!slices.Contains([]string{"starting", "working", "needs_input", "done"}, e.status) {
		return false
	}
	if e.prompt, ok = stringOrMissing(payload, "prompt"); !ok {
		return false
	}
	if e.tool, ok = stringOrMissing(payload, "tool"); !ok {
		return false
	}
	if e.detail, ok = stringOrMissing(payload, "detail"); !ok {
		return false
	}
	return reduceStatus(h, e, statusOptions{})
}

var piSessionID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,160}$`)

// piText: no control or format characters in it.
func piText(s string, max int) bool {
	return s != "" && units(s) <= max && !strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf) })
}

func normalizePiHook(v any) (statusEvent, bool) {
	var e statusEvent
	if !isRecord(v) {
		return e, false
	}
	sid, _ := jget(v, "sessionId").(string)
	if !piSessionID.MatchString(sid) {
		return e, false
	}
	e.sessionID = sid
	e.typ, _ = jget(v, "type").(string)
	e.status, _ = jget(v, "status").(string)
	if !slices.Contains([]string{"session", "prompt", "tool", "question", "error"}, e.typ) || !slices.Contains([]string{"starting", "working", "needs_input", "done"}, e.status) {
		return e, false
	}
	var ok bool
	if e.prompt, ok = stringOrMissing(v, "prompt"); !ok || units(e.prompt) > maxText {
		return e, false
	}
	if jhas(v, "tool") {
		if e.tool, ok = jget(v, "tool").(string); !ok || !piText(e.tool, 160) {
			return e, false
		}
	}
	return e, true
}

func piHook(h handle, _ string, payload any) bool {
	e, ok := normalizePiHook(payload)
	// Pi is up once its extension reports, so the desk isn't stuck at start any more. A session
	// starting (a new one, or one resumed) leaves it ready for a prompt.
	return ok && reduceStatus(h, e, statusOptions{onReport: func() { *h.BootBlocked() = false }, idleOnStart: true})
}

// --- The routes -----------------------------------------------------------------------------------

// hookRoute is a provider's hook route, /hooks/<provider>.
type hookRoute struct {
	// strictJSON: a body that isn't JSON is turned away (400); otherwise it still counts as the
	// event, with nothing in it.
	strictJSON bool
	handle     func(h handle, event string, payload any) bool
}

var hookRoutes = map[string]hookRoute{
	"claude":      {false, claudeHook},
	"codex":       {true, codexHook},
	"cursor":      {true, cursorHook},
	"antigravity": {true, antigravityHook},
	"grok":        {true, lifecycleHook(normalizeGrokHook)},
	"muse":        {true, lifecycleHook(normalizeMuseHook)},
	"opencode":    {true, openCodeHook},
	"pi":          {true, piHook},
}

// HookStrictJSON says whether route is a hook route, and whether its bodies must be JSON.
func HookStrictJSON(route string) (strict, ok bool) {
	r, ok := hookRoutes[route]
	return r.strictJSON, ok
}

// newHookState is a provider's own state on one of its workers, for its hooks.
func newHookState(provider string) any {
	switch provider {
	case "codex":
		return newCodexState()
	case "opencode", "pi":
		return &statusState{}
	}
	return nil
}
