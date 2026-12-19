package providers

import (
	"encoding/json"
	"errors"
	"strings"
)

// Claude Code has no command that lists its models, but its SDK mode does: started with
// stream-json in and out, it answers an "initialize" control request with the models its /model
// offers this account, each with what it's called, what it's for, the efforts it takes and whether
// it's behind "More models". Nothing is sent to a model, so it costs nothing, and the CLI exits as
// soon as its stdin closes. Hooks and MCP servers are left off: none of them changes the list.

// claudeInitArgs start Claude Code to be asked, and claudeInit is what it's asked.
var (
	claudeInitArgs = []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`}
	claudeInit     = `{"type":"control_request","request_id":"hive-deck-models","request":{"subtype":"initialize"}}` + "\n"
)

func runClaudeInit(file string, args []string, cwd string, max int64) (string, error) {
	return runModelCommandWith(file, args, cwd, max, claudeInit)
}

// fetchClaude reads the models out of Claude Code's answer to "initialize". Its "default" entry is
// left to the pickers' own Default.
func fetchClaude(run ModelRunner, command, cwd string) ([]ModelOption, error) {
	bad := errors.New("Claude Code model list unavailable")
	out, err := run(command, claudeInitArgs, cwd, modelDetailsMax)
	if err != nil {
		return nil, bad
	}
	for _, line := range strings.Split(out, "\n") {
		var msg struct {
			Type     string `json:"type"`
			Response struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Response  struct {
					Models []map[string]any `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil || msg.Type != "control_response" || msg.Response.RequestID != "hive-deck-models" || msg.Response.Subtype != "success" {
			continue
		}
		var models []ModelOption
		for _, m := range msg.Response.Response.Models {
			id, _ := m["value"].(string)
			if !ValidModel("claude", id) {
				continue
			}
			opt := ModelOption{ID: id, Name: shownName(m["displayName"], id), Note: shownName(m["description"], id)}
			opt.More, _ = m["overflow"].(bool)
			if levels, ok := m["supportedEffortLevels"].([]any); ok {
				opt.Efforts, opt.effortsKnown = knownEfforts(levels), true
			} else if takes, _ := m["supportsEffort"].(bool); !takes {
				opt.effortsKnown = true
			}
			models = append(models, opt)
		}
		if len(models) == 0 {
			return nil, bad
		}
		return unique(models), nil
	}
	return nil, bad
}
