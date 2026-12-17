package custom

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// hookEvent is a hook event's name as Claude Code spells them: PreToolUse, Stop, SessionStart.
var hookEvent = regexp.MustCompile(`^[A-Z][A-Za-z]{1,40}$`)

// readHooks adds a folder's hooks.json to into: {"hooks": {<event>: [{matcher, hooks: [{type:
// "command", command}]}]}}, as Claude Code's settings and plugins write them. Each event's groups
// follow the ones before them, so a floor's hooks run after the machine's.
func readHooks(root fs.FS, where string, into map[string][]json.RawMessage, problem func(string)) {
	b, err := readSmall(root, "hooks.json")
	if err != nil {
		if !os.IsNotExist(err) {
			problem(filepath.Join(where, "hooks.json") + ": " + err.Error())
		}
		return
	}
	var file struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		problem(filepath.Join(where, "hooks.json") + `: not {"hooks": {<event>: [...]}}: ` + err.Error())
		return
	}
	for event, groups := range file.Hooks {
		if !hookEvent.MatchString(event) {
			problem(filepath.Join(where, "hooks.json") + ": " + event + " isn't a hook event")
			continue
		}
		for _, g := range groups {
			var group struct {
				Hooks []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"hooks"`
			}
			if json.Unmarshal(g, &group) != nil || len(group.Hooks) == 0 {
				problem(filepath.Join(where, "hooks.json") + ": a " + event + " entry has no hooks")
				continue
			}
			into[event] = append(into[event], g)
		}
	}
}

// writeHooks puts the hooks in the Claude Code plugin, where it runs them as its own.
func writeHooks(plugin string, hooks map[string][]json.RawMessage) error {
	if len(hooks) == 0 {
		return nil
	}
	b, err := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(plugin, "hooks"), 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(plugin, "hooks", "hooks.json"), append(b, '\n'), 0o600)
}
