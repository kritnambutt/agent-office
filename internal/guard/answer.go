package guard

import (
	"bytes"
	"encoding/json"
)

// Answer is d as the provider's PreToolUse hook answers it, and whether that CLI can take it. A CLI
// that can't gets "{}" (no decision of the office's: it goes as it would have).
//
//   - Claude Code (and a custom --agent on its hooks): permissionDecision allow, ask or deny, with
//     updatedInput for changed arguments; a decision with no Action changes only the arguments.
//   - Codex: deny, and allow with updatedInput; it has no "ask", and a bare allow isn't one of its
//     answers, so those change nothing.
//   - Antigravity (agy): decision auto_approve, force_ask or deny, and overwrite for the changed
//     arguments (merged into the call's).
//   - Cursor, Grok, Muse, OpenCode, Pi: none yet.
func Answer(provider string, d *Decision) (string, bool) {
	if d == nil || (d.Action == "" && (provider != "claude" || d.Args == nil)) {
		return "{}", false
	}
	switch provider {
	case "claude":
		out := map[string]any{"hookEventName": "PreToolUse"}
		if d.Action != "" {
			// With none, only the arguments change: it's asked about or not as it would have been.
			out["permissionDecision"] = d.Action
		}
		if d.Action == "deny" {
			out["permissionDecisionReason"] = reason(d)
		} else if d.Reason != "" {
			out["permissionDecisionReason"] = d.Reason
		}
		if d.Args != nil && d.Action != "deny" {
			out["updatedInput"] = d.Args
		}
		return text(map[string]any{"hookSpecificOutput": out}), true
	case "codex":
		out := map[string]any{"hookEventName": "PreToolUse"}
		switch {
		case d.Action == "deny":
			out["permissionDecision"] = "deny"
			out["permissionDecisionReason"] = reason(d)
		case d.Action == "allow" && d.Args != nil:
			out["permissionDecision"] = "allow"
			out["updatedInput"] = d.Args
		default:
			return "{}", false
		}
		return text(map[string]any{"hookSpecificOutput": out}), true
	case "antigravity":
		out := map[string]any{"decision": map[string]string{"allow": "auto_approve", "ask": "force_ask", "deny": "deny"}[d.Action]}
		if d.Reason != "" {
			out["reason"] = d.Reason
		}
		if d.Args != nil && d.Action != "deny" {
			changed := map[string]any{}
			for _, k := range d.Changed {
				changed[k] = d.Args[k]
			}
			out["overwrite"] = changed
		}
		return text(out), true
	}
	return "{}", false
}

func reason(d *Decision) string {
	if d.Reason != "" {
		return d.Reason
	}
	return "Refused by the office's guard rules"
}

func text(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return "{}"
	}
	return string(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
}
