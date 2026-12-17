package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// RunHook is `agent-office hook <provider> <event> [worker]`, what an agent's hook runs in place of
// the Node office's .cjs helpers: it reads the hook's input, keeps only the bounded fields the office
// needs (never a tool's output or the assistant's messages), posts them to the office on
// $AGENT_OFFICE_HOOK_URL, and answers the agent the way each one wants. It never fails the hook.
func RunHook(args []string, stdin io.Reader, stdout io.Writer, getenv func(string) string) {
	if len(args) < 2 {
		return
	}
	h := hookRun{provider: args[0], event: args[1], in: stdin, out: stdout, env: getenv}
	if len(args) > 2 {
		h.worker = args[2]
	}
	switch h.provider {
	case "claude":
		h.claude()
	case "codex":
		h.codex()
	case "antigravity":
		h.antigravity()
	case "cursor":
		h.cursor()
	case "grok":
		h.grok()
	case "muse":
		h.muse()
	}
}

type hookRun struct {
	provider, event, worker string
	in                      io.Reader
	out                     io.Writer
	env                     func(string) string
	answered                bool
}

const (
	hookMaxID   = 160
	hookMaxText = 20000
)

// answer prints {} once: for most agents, no decision of the office's own.
func (h *hookRun) answer() {
	if !h.answered {
		_, _ = io.WriteString(h.out, "{}")
	}
	h.answered = true
}

// read is the hook's input, or nil when there's more than max of it.
func (h *hookRun) read(max int64) []byte {
	data, err := io.ReadAll(io.LimitReader(h.in, max+1))
	if int64(len(data)) > max {
		_, _ = io.Copy(io.Discard, h.in) // the agent writes it all before reading the answer
		return nil
	}
	if err != nil {
		return nil
	}
	return data
}

// input is the hook's input as a JSON object, or nil.
func (h *hookRun) input(max int64) map[string]any {
	data := h.read(max)
	if data == nil {
		return nil
	}
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	m, _ := v.(map[string]any)
	return m
}

// post sends body to the office's /hooks/<provider> route and says whether it was taken.
func (h *hookRun) post(worker string, body any) bool {
	ok, _ := h.postAnswer(worker, body)
	return ok
}

// decision is the office's answer to a PreToolUse, when the guard decided the call: a JSON object
// other than {}, which the hook prints for its agent ("" for none).
func decision(res *http.Response) string {
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return ""
	}
	var v map[string]any
	if json.Unmarshal(data, &v) != nil || len(v) == 0 {
		return ""
	}
	return string(bytes.TrimSpace(data))
}

// decision prints the office's decision on a tool call, if it made one.
func (h *hookRun) decision(res *http.Response) {
	if d := decision(res); d != "" {
		_, _ = io.WriteString(h.out, d)
		h.answered = true
	}
}

// postAnswer is post, with the guard's decision when the office made one (see decision).
func (h *hookRun) postAnswer(worker string, body any) (bool, string) {
	base, token := h.env("AGENT_OFFICE_HOOK_URL"), h.env("AGENT_OFFICE_HOOK_TOKEN")
	if base == "" || token == "" || worker == "" {
		return false, ""
	}
	u, err := hookURL(base, "/hooks/"+h.provider, worker, h.event)
	if err != nil {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(jsonText(body, "")))
	if err != nil {
		return false, ""
	}
	req.Header.Set("authorization", "Bearer "+token)
	req.Header.Set("content-type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, ""
	}
	defer res.Body.Close()
	answer := ""
	// Claude Code's PostToolUse takes words for the model too: the office's nudge toward its code
	// tools (internal/workers/nudge.go).
	if h.event == "PreToolUse" || (h.event == "PostToolUse" && h.provider == "claude") {
		answer = decision(res)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode >= 200 && res.StatusCode < 300, answer
}

// hookURL is `new URL(path, base)` with ?worker=&event=, as the Node helpers make it.
func hookURL(base, path, worker, event string) (string, error) {
	b, err := url.Parse(base)
	if err != nil || b.Scheme == "" {
		return "", errOr(err)
	}
	u := b.ResolveReference(&url.URL{Path: path})
	u.RawQuery = "worker=" + url.QueryEscape(worker) + "&event=" + url.QueryEscape(event)
	return u.String(), nil
}

func errOr(err error) error {
	if err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

// jsSpace is a character JavaScript's trim takes off.
func jsSpace(r rune) bool { return (unicode.IsSpace(r) && r != 0x85) || r == 0xfeff }

func jsTrim(s string) string { return strings.TrimFunc(s, jsSpace) }

// allowed is a trimmed string no longer than max, or "".
func allowed(v any, max int) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	if s = jsTrim(s); utf16Len(s) > max {
		return ""
	}
	return s
}

func hasText(v any) bool {
	s, ok := v.(string)
	return ok && jsTrim(s) != ""
}

// short is the first max UTF-16 units of a string, as JavaScript's slice; ok is false for anything
// that isn't a string.
func short(v any, max int) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	if utf16Len(s) <= max {
		return s, true
	}
	return string(utf16.Decode(utf16.Encode([]rune(s))[:max])), true
}

// pick is the first of keys input has, null included, as the helpers' pick.
func pick(input map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := input[k]; ok {
			return v
		}
	}
	return nil
}

func setIf(body *ordered, key, value string) {
	if value != "" {
		body.set(key, value)
	}
}

// ---------------------------------------------------------------------------

// claude posts the hook's input as it is, retrying while the office restarts. Claude Code runs it
// only where curl is missing (see writeClaudeSettings).
func (h *hookRun) claude() {
	data, _ := io.ReadAll(io.LimitReader(h.in, 64<<20))
	base, token, worker := h.env("AGENT_OFFICE_HOOK_URL"), h.env("AGENT_OFFICE_HOOK_TOKEN"), h.env("AGENT_OFFICE_WORKER_ID")
	if base == "" || worker == "" {
		return
	}
	u, err := url.Parse(base + "/hooks/claude")
	if err != nil {
		return
	}
	u.RawQuery = "worker=" + url.QueryEscape(worker) + "&event=" + url.QueryEscape(h.event)
	for try := hookTries; try > 0; try-- {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(data))
		if err != nil {
			cancel()
			return
		}
		req.Header.Set("authorization", "Bearer "+token)
		req.Header.Set("content-type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			if h.event == "PreToolUse" {
				h.decision(res)
			}
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			cancel()
			return
		}
		cancel()
		if !refused(err) {
			return
		}
		time.Sleep(time.Second)
	}
}

func refused(err error) bool { return strings.Contains(err.Error(), "connection refused") }

func (h *hookRun) codex() {
	ok := false
	defer func() {
		if ok {
			h.answer()
		}
	}()
	input := h.input(64 << 10)
	if input == nil || !slices.Contains(CodexEvents, h.event) {
		return
	}
	session := allowed(input["session_id"], hookMaxID)
	if session == "" {
		return
	}
	body := obj("session_id", session, "hook_event_name", h.event)
	if hasText(input["agent_id"]) || hasText(input["agent_type"]) || strings.HasPrefix(h.event, "Subagent") {
		agent := allowed(input["agent_id"], hookMaxID)
		if agent == "" {
			return
		}
		body.set("agent_id", agent)
		setIf(body, "agent_type", allowed(input["agent_type"], hookMaxID))
	}
	if h.event == "SessionStart" {
		setIf(body, "source", allowed(input["source"], hookMaxID))
	}
	if h.event == "UserPromptSubmit" {
		setIf(body, "prompt", allowed(input["prompt"], hookMaxText))
	}
	if h.event == "PreToolUse" || h.event == "PostToolUse" || h.event == "PermissionRequest" {
		setIf(body, "tool_name", allowed(input["tool_name"], hookMaxID))
		setIf(body, "tool_use_id", allowed(input["tool_use_id"], hookMaxID))
	}
	setIf(body, "turn_id", allowed(input["turn_id"], hookMaxID))
	setIf(body, "transcript_path", allowed(input["transcript_path"], 4096))
	// The call's arguments, for the guard's rules (the Go office's own; the Node office's helper
	// leaves them out). A call too big to pass on is checked by its tool's name alone.
	if h.event == "PreToolUse" {
		if args, isObj := input["tool_input"].(map[string]any); isObj {
			if b, err := json.Marshal(args); err == nil && len(b) <= 64<<10 {
				body.set("tool_input", args)
			}
		}
	}
	var answer string
	ok, answer = h.postAnswer(h.env("AGENT_OFFICE_WORKER_ID"), body)
	if answer != "" {
		_, _ = io.WriteString(h.out, answer)
		h.answered = true
	}
}

// antigravity forwards the conversation ids, the prompt, and the tool call's name and arguments
// (cut short). A PreToolUse hook answers nothing: any JSON is a decision on the tool call.
func (h *hookRun) antigravity() {
	defer func() {
		if h.event != "PreToolUse" {
			h.answer()
		}
	}()
	input := h.input(16 << 20)
	worker := h.env("AGENT_OFFICE_WORKER_ID")
	if input == nil || !slices.Contains(AntigravityEvents, h.event) || h.env("AGENT_OFFICE_HOOK_URL") == "" || h.env("AGENT_OFFICE_HOOK_TOKEN") == "" || worker == "" {
		return
	}
	// Every model call runs PreInvocation: only a turn's first is news.
	if n, isNum := input["invocationNum"].(float64); h.event == "PreInvocation" && (!isNum || n != 0) {
		return
	}
	body := obj()
	shortIf(body, "conversationId", input["conversationId"], 160)
	shortIf(body, "rootConversationId", input["rootConversationId"], 160)
	body.set("hookEventName", h.event)
	// Where its transcript is, for what it spends, and the model it runs on (only the Go office's
	// hooks.json asks for PostInvocation).
	shortIf(body, "transcriptPath", input["transcriptPath"], 4096)
	shortIf(body, "modelName", input["modelName"], 160)
	if h.event == "PostInvocation" {
		if n, isNum := input["invocationNum"].(float64); isNum {
			body.set("invocationNum", n)
		}
	}
	if h.event == "PreInvocation" {
		body.set("invocationNum", 0)
		shortIf(body, "lastUserInput", input["lastUserInput"], 20000)
	}
	if h.event == "PostToolUse" {
		shortIf(body, "error", input["error"], 200)
	}
	if call, isObj := jsObject(input["toolCall"]); isObj {
		args := obj()
		if a, isObj := jsObject(call["args"]); isObj {
			for _, key := range []string{"toolSummary", "CommandLine", "Path", "Query", "Url", "Role", "TypeName", "Prompt"} {
				if v, _ := short(a[key], 2000); v != "" {
					args.set(key, v)
				}
			}
		}
		tool := obj()
		shortIf(tool, "id", call["id"], 160)
		shortIf(tool, "name", call["name"], 160)
		tool.set("args", args)
		body.set("toolCall", tool)
	}
	// A PreToolUse prints nothing unless the guard decided the call: then its decision.
	if _, answer := h.postAnswer(worker, body); answer != "" && h.event == "PreToolUse" {
		_, _ = io.WriteString(h.out, answer)
	}
}

// jsObject is v when JavaScript's typeof says "object" (arrays too) and it isn't null.
func jsObject(v any) (map[string]any, bool) {
	switch o := v.(type) {
	case map[string]any:
		return o, true
	case []any:
		return map[string]any{}, true
	}
	return nil, false
}

func shortIf(body *ordered, key string, v any, max int) {
	if s, ok := short(v, max); ok {
		body.set(key, s)
	}
}

var cursorChildFields = []string{"subagent_id", "subagent_type", "parent_conversation_id", "agent_id", "agent_type"}

// cursor speaks only for the worker its entry was written for: every Cursor session in the folder
// runs it. It always answers {}, so Cursor's permission prompts are as they'd be without it.
func (h *hookRun) cursor() {
	defer h.answer()
	input := h.input(16 << 20)
	if input == nil || !slices.Contains(CursorEvents, h.event) || h.env("AGENT_OFFICE_HOOK_URL") == "" || h.env("AGENT_OFFICE_HOOK_TOKEN") == "" || h.worker == "" || h.env("AGENT_OFFICE_WORKER_ID") != h.worker {
		return
	}
	if slices.ContainsFunc(cursorChildFields, func(k string) bool { return hasText(input[k]) }) || input["is_background_agent"] == true {
		return
	}
	id, has := input["conversation_id"]
	if !has {
		id = input["session_id"]
	}
	session := allowed(id, hookMaxID)
	if session == "" {
		return
	}
	body := obj("conversation_id", session, "hook_event_name", h.event)
	if p, _ := input["prompt"].(string); h.event == "beforeSubmitPrompt" && jsTrim(p) != "" {
		body.set("prompt", must(short(jsTrim(p), hookMaxText)))
	}
	if h.event == "preToolUse" || h.event == "postToolUse" || h.event == "postToolUseFailure" {
		setIf(body, "tool_name", allowed(input["tool_name"], hookMaxID))
		setIf(body, "tool_use_id", allowed(input["tool_use_id"], hookMaxID))
	}
	h.post(h.worker, body)
}

func must(s string, _ bool) string { return s }

// lifecycle is Grok's and Muse's helper, which differ only in their events and field names.
type lifecycle struct {
	events     []string
	child      []string
	toolEvents []string
	tool       []string
	stops      []string
	// The event can come in the payload (Muse).
	named bool
}

func (h *hookRun) lifecycle(l lifecycle) {
	ok := false
	defer func() {
		if ok {
			h.answer()
		}
	}()
	input := h.input(64 << 10)
	if input == nil || (!l.named && !slices.Contains(l.events, h.event)) {
		return
	}
	event := h.event
	if l.named && !slices.Contains(l.events, event) {
		event = allowed(pick(input, "hook_event_name", "hookEventName"), hookMaxID)
	}
	if !slices.Contains(l.events, event) || hasText(pick(input, l.child...)) {
		return
	}
	session := allowed(pick(input, "sessionId", "session_id"), hookMaxID)
	if session == "" {
		return
	}
	h.event = event
	body := obj("session_id", session, "hook_event_name", event)
	if event == "SessionStart" {
		setIf(body, "source", allowed(pick(input, "source"), hookMaxID))
	}
	if event == "UserPromptSubmit" {
		setIf(body, "prompt", allowed(pick(input, "prompt"), hookMaxText))
	}
	if slices.Contains(l.toolEvents, event) {
		setIf(body, "tool_name", allowed(pick(input, l.tool...), hookMaxID))
		setIf(body, "tool_use_id", allowed(pick(input, "toolUseId", "tool_use_id"), hookMaxID))
	}
	if event == "Notification" {
		setIf(body, "notification_type", allowed(pick(input, "notificationType", "notification_type"), hookMaxID))
	}
	if slices.Contains(l.stops, event) {
		setIf(body, "reason", allowed(pick(input, "reason"), hookMaxID))
	}
	ok = h.post(h.env("AGENT_OFFICE_WORKER_ID"), body)
}

func (h *hookRun) grok() {
	h.lifecycle(lifecycle{
		events:     GrokEvents,
		child:      []string{"subagentType", "subagent_type", "agent_id", "agent_type"},
		toolEvents: []string{"PreToolUse", "PostToolUse"},
		tool:       []string{"toolName", "tool_name"},
		stops:      []string{"Stop", "StopFailure", "StopCancelled"},
	})
}

func (h *hookRun) muse() {
	h.lifecycle(lifecycle{
		events:     MuseEvents,
		child:      []string{"subagentType", "subagent_type", "agent_id", "agent_type", "parent_session_id", "parent_session"},
		toolEvents: []string{"PreToolUse", "PostToolUse", "PostToolUseFailure", "PermissionRequest"},
		tool:       []string{"toolName", "tool_name", "tool"},
		stops:      []string{"Stop", "StopFailure"},
		named:      true,
	})
}
