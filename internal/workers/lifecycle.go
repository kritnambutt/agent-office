package workers

import (
	"regexp"

	"github.com/kritnambutt/agent-office/internal/actions"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// The turn-by-turn life of an agent as its hooks tell it: its session starting, prompts, tool calls,
// questions and permission prompts, and the end of each turn (src/server/workers/lifecycle.ts).
// Grok, Muse, Cursor, Antigravity and Codex report theirs as compacted events that all run through
// reduceLifecycle, Codex following its tool calls one by one; Claude Code's own hook is built from
// the same steps (hooks_claude.go). OpenCode's plugin and Pi's extension report statuses instead
// (reduceStatus).

// handle is one worker as its provider's hook sees it: what it is and how it's doing, and what the
// hook may do with it. Narrow on purpose, like the Node office's WorkerHandle, so the hooks never
// reach into the manager (and play just as well against a test's handle).
type handle interface {
	Info() *protocol.WorkerInfo
	// Running: its process is running in a terminal.
	Running() bool
	// BootBlocked: stuck on a trust, login or first-run screen, rather than asking anything.
	BootBlocked() *bool
	// LeftNeedsInputAt is when it last stopped needing input (ms): a permission prompt right after
	// that is a late one for what was just answered.
	LeftNeedsInputAt() *float64
	// FailStreak is the test runs and builds that have failed in a row.
	FailStreak() *int
	// Transcript is where its session's tokens and cost are read from (Claude Code's).
	Transcript() string
	SetTranscript(path string)
	// PendingPrompt is a prompt its start couldn't pass on the command line, typed in once it's up.
	PendingPrompt() *string
	// State is its provider's own state on it (newHookState).
	State() any
	// Keep saves key with the worker in workers.json (nil leaves it out): what its provider's state keeps.
	Keep(key string, value any)
	Inside() *inside
	Now() float64

	SetStatus(protocol.WorkerStatus)
	Emit()
	Persist()
	NotePrompt(prompt string)
	NoteTool(tool string)
	// NotePr: a shell command it ran and what that printed (a pull request it opened that way is its own).
	NotePr(command any, output string)
	ClearTask()
	// ScheduleScan reads its usage again in a moment (hooks come in bursts).
	ScheduleScan()
	Prompt(text string) string
}

// latePromptGraceMs: a permission prompt this soon after the worker stopped needing input is the
// late one for what was just answered.
const latePromptGraceMs = 5000

// asks are the tools that ask the person something: the worker needs input until they're answered.
var asks = regexp.MustCompile(`(?:^|[._])(?:AskUserQuestion|ask_user_question|request_user_input)$`)

// report is a lifecycle hook event as a provider's normalizer compacts it.
type report struct {
	sessionID        string
	event            string
	source           string
	prompt           string
	tool             string
	hasTool          bool
	detail           string
	hasDetail        bool
	input            any
	toolUseID        string
	notificationType any
}

// toolTracker follows tool calls one by one, for a provider whose hooks never say a question was
// answered (Codex): a call that asked the person something, or wanted permission, keeps the worker
// needing input until that call is over.
type toolTracker interface {
	clear()
	started(tool, toolUseID string)
	permission(tool string)
	finished(toolUseID string)
	waiting() bool
}

// lifecycleOptions are where a provider's lifecycle differs.
type lifecycleOptions struct {
	// onSessionSwitch: another session replaced the one the worker had, and its task was cleared.
	onSessionSwitch func()
	// onReport: each event it takes, once its session is settled.
	onReport func()
	tools    toolTracker
}

// notified: a permission prompt needs the person (unless it's the late one for what was just
// answered), the idle prompt ends a turn.
func notified(h handle, typ any, now float64) {
	switch typ {
	case "permission_prompt":
		if now-*h.LeftNeedsInputAt() > latePromptGraceMs {
			h.SetStatus("needs_input")
		}
	case "idle_prompt":
		if h.Info().Status == "working" {
			h.SetStatus("done")
		}
	}
}

// answered: a tool call ended. If it was waiting on the person, it has its answer and carries on.
func answered(h handle, now float64) {
	if h.Info().Status == "needs_input" {
		*h.LeftNeedsInputAt() = now
		h.SetStatus("working")
	}
}

// wantsPermission: it wants permission for what.
func wantsPermission(h handle, what string) {
	a := "Wants permission: " + what
	h.Info().Activity = &a
	h.SetStatus("needs_input")
}

// setAction is the action for a tool call on its card, none when there's none.
func setAction(info *protocol.WorkerInfo, tool any, input any) {
	if a := actions.Tool(tool, input); a != "" {
		action := protocol.WorkerAction(a)
		info.Action = &action
	} else {
		info.Action = nil
	}
}

// reduceLifecycle takes one compacted hook event for a worker. An event from another session is
// only taken when that session starts (a /clear, say), and the worker's task starts over with it.
// Says whether it was taken.
func reduceLifecycle(h handle, r report, o lifecycleOptions) bool {
	info := h.Info()
	if info.SessionId != nil && *info.SessionId != r.sessionID && r.event != "SessionStart" {
		return false
	}
	if info.SessionId == nil || *info.SessionId != r.sessionID {
		if info.SessionId != nil {
			h.ClearTask()
			if o.onSessionSwitch != nil {
				o.onSessionSwitch()
			}
		}
		id := r.sessionID
		info.SessionId = &id
		h.Persist()
	}
	if o.onReport != nil {
		o.onReport()
	}
	*h.BootBlocked() = false
	tools := o.tools
	busy := func() {
		if tools.waiting() {
			h.SetStatus("needs_input")
		} else {
			h.SetStatus("working")
		}
	}
	switch r.event {
	case "SessionStart":
		if tools != nil {
			tools.clear()
		}
		h.Inside().clear(info)
		if r.source == "clear" {
			h.ClearTask()
		}
		info.Activity = nil
		if info.Status == "starting" || info.Status == "needs_input" {
			h.SetStatus("idle")
		}
		// A prompt its start couldn't take on the command line (a Muse resume): now it can.
		if p := h.PendingPrompt(); *p != "" {
			text := *p
			*p = ""
			h.Prompt(text)
		}
	case "UserPromptSubmit":
		if tools != nil {
			tools.clear()
		}
		info.Action = nil
		if r.prompt != "" {
			a := truncate(r.prompt, 80)
			info.Activity = &a
			h.NotePrompt(r.prompt)
		}
		h.SetStatus("working")
	case "PreToolUse":
		what := "Using a tool"
		if r.hasDetail {
			what = r.detail
		} else if r.hasTool {
			what = r.tool
		}
		a := truncate(what, 80)
		info.Activity = &a
		var tool any
		if r.hasTool {
			tool = r.tool
		}
		setAction(info, tool, r.input)
		h.NoteTool(a)
		noteInside(info, "tool", a, h.Now(), "", nil)
		switch {
		case tools != nil:
			tools.started(r.tool, r.toolUseID)
			busy()
		case asks.MatchString(r.tool):
			h.SetStatus("needs_input")
		case info.Status != "working":
			h.SetStatus("working")
		default:
			h.Emit()
		}
	case "PermissionRequest":
		if tools != nil {
			tools.permission(r.tool)
		}
		what := "tool"
		if r.hasTool {
			what = r.tool
		}
		wantsPermission(h, truncate(what, 80))
	case "PostToolUse", "PostToolUseFailure":
		if tools != nil {
			tools.finished(r.toolUseID)
			busy()
		} else {
			answered(h, h.Now())
		}
	case "Notification":
		notified(h, r.notificationType, h.Now())
	case "Stop", "StopFailure", "StopCancelled", "Interrupt":
		if tools != nil {
			tools.clear()
		}
		h.SetStatus("done")
	}
	h.Emit()
	h.Persist()
	return true
}

// statusEvent is one status as OpenCode's plugin and Pi's extension report it.
type statusEvent struct {
	typ, sessionID, status string
	prompt, tool, detail   string
}

// statusState is what a worker that reports statuses keeps of them.
type statusState struct {
	// error keeps the desk visibly actionable until a new turn starts.
	error bool
}

// statusOptions are where a provider's statuses differ.
type statusOptions struct {
	onReport func()
	// idleOnStart: its session starting leaves it idle whatever it was doing, not only while it
	// was starting up.
	idleOnStart bool
}

// reduceStatus takes one status event for a worker. An event from another session is only taken
// when that session starts, and the worker's task starts over with it. Says whether it was taken.
func reduceStatus(h handle, p statusEvent, o statusOptions) bool {
	info := h.Info()
	state := h.State().(*statusState)
	starting := p.typ == "session" && p.status == "starting"
	if info.SessionId != nil && *info.SessionId != p.sessionID && !starting {
		return false
	}
	if info.SessionId == nil || (starting && *info.SessionId != p.sessionID) {
		switching := info.SessionId != nil
		id := p.sessionID
		info.SessionId = &id
		if switching {
			info.Usage = nil
			h.ClearTask()
			info.Activity = nil
			h.SetStatus("idle")
		}
		state.error = false
		h.Persist()
	}
	if o.onReport != nil {
		o.onReport()
	}
	if p.typ == "error" {
		state.error = true
	} else if p.status == "working" || p.prompt != "" {
		state.error = false
	}
	switch {
	case p.prompt != "":
		a := truncate(p.prompt, 80)
		info.Activity = &a
		info.Action = nil
		h.NotePrompt(p.prompt)
	case p.tool != "":
		a := truncate(p.tool, 80)
		info.Activity = &a
		setAction(info, p.tool, nil)
	case p.detail != "":
		a := truncate(p.detail, 80)
		info.Activity = &a
	}
	switch {
	case p.status == "needs_input":
		h.SetStatus("needs_input")
	case p.status == "working":
		h.SetStatus("working")
	case p.status == "done" && h.Running():
		if state.error {
			h.SetStatus("needs_input")
		} else {
			h.SetStatus("done")
		}
	case p.status == "starting" && (info.Status == "starting" || o.idleOnStart):
		h.SetStatus("idle")
	default:
		h.Emit()
	}
	return true
}
