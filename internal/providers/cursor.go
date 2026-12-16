package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/kritnambutt/agent-office/internal/config"
)

// Cursor CLI (cursor-agent) reads hooks from ~/.cursor/hooks.json, the person's own, which the
// office never touches, and from <folder>/.cursor/hooks.json. Its terminal only fires the prompt and
// stop hooks when one of those two has them, so each worker's own entries go into the hooks.json of
// the folder it works in as it starts, and come out again when it ends.

// CursorEvents are Cursor's hook events the office listens to, in hooks.json's order.
var CursorEvents = []string{"sessionStart", "beforeSubmitPrompt", "preToolUse", "postToolUse", "postToolUseFailure", "stop"}

const (
	// cursorNodeHook is the Node office's helper: its entries are the office's too.
	cursorNodeHook = "agent-office-cursor-hook.cjs"
	// cursorGoHook marks this office's entries.
	cursorGoHook = `'hook' 'cursor'`
)

type cursorSetup struct{ Exe string }

var cursorWorkerID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var cursorFiles = struct {
	sync.Mutex
	// A project's own hooks.json as it was before the office's first entry went in, to put back exactly.
	originals map[string]string
}{originals: map[string]string{}}

func cursorHooksPath(cwd string) string { return filepath.Join(cwd, ".cursor", "hooks.json") }

func hasCursorOffice(text string) bool {
	return strings.Contains(text, cursorNodeHook) || strings.Contains(text, cursorGoHook)
}

// isCursorOffice says whether a hook entry is the office's, and workerID's when one is named.
func isCursorOffice(entry json.RawMessage, workerID string) bool {
	var e struct {
		Command any `json:"command"`
	}
	if json.Unmarshal(entry, &e) != nil {
		return false
	}
	command, ok := e.Command.(string)
	return ok && hasCursorOffice(command) && (workerID == "" || strings.HasSuffix(command, " "+shellQuote(workerID)))
}

// readCursorHooks is the folder's hooks.json and its text; exists without a config is one the
// office can't read (it's left alone).
func readCursorHooks(file string) (cfg, hooks *rawObj, text string, exists bool) {
	cfg, text, exists = readHooksFile(file)
	if cfg == nil {
		return nil, nil, text, exists
	}
	if hooks = cfg.obj("hooks"); hooks == nil {
		return nil, nil, text, true
	}
	return cfg, hooks, text, true
}

// stripCursor takes workerID's entries (or every office entry, for "") out of hooks.
func stripCursor(hooks *rawObj, workerID string) {
	for _, event := range slices.Clone(hooks.keys) {
		entries, ok := hooks.array(event)
		if !ok || !slices.ContainsFunc(entries, func(e json.RawMessage) bool { return isCursorOffice(e, workerID) }) {
			continue
		}
		kept := slices.DeleteFunc(entries, func(e json.RawMessage) bool { return isCursorOffice(e, workerID) })
		if len(kept) > 0 {
			hooks.setValue(event, kept)
		} else {
			hooks.del(event)
		}
	}
}

var firstIndent = regexp.MustCompile(`(?m)^([ \t]+)\S`)

// formatLike is v as text, laid out the way like was.
func formatLike(v any, like string, had bool) string {
	indent := "  "
	if m := firstIndent.FindStringSubmatch(like); had && m != nil {
		indent = m[1]
	}
	out := indented(v, indent)
	if !had || strings.HasSuffix(like, "\n") {
		out += "\n"
	}
	return out
}

// AddCursorHooks puts a worker's hook entries in the hooks.json of the folder it works in, next to
// whatever the project has there. Each entry names its worker, and the helper only speaks for that
// one, so workers sharing a folder don't report for each other. Says whether they're in.
func AddCursorHooks(cwd, exe, workerID string) bool {
	if !cursorWorkerID.MatchString(workerID) {
		return false
	}
	cursorFiles.Lock()
	defer cursorFiles.Unlock()
	file := cursorHooksPath(cwd)
	cfg, hooks, before, exists := readCursorHooks(file)
	if exists && cfg == nil {
		return false
	}
	if !exists {
		cfg, hooks = newRawObj(), newRawObj()
		cfg.setValue("version", 1)
	}
	// The project's own file, untouched until now: kept to put back as it was.
	if exists && !hasCursorOffice(before) {
		cursorFiles.originals[file] = before
	}
	// Left behind by a run that was cut off.
	stripCursor(hooks, workerID)
	for _, event := range CursorEvents {
		entries, _ := hooks.array(event)
		command := shellJoin(exe, "hook", "cursor", event, workerID)
		hooks.setValue(event, append(entries, json.RawMessage(jsonText(obj("command", command, "timeout", 5), ""))))
	}
	cfg.setValue("hooks", hooks)
	if os.MkdirAll(filepath.Dir(file), 0o755) != nil || os.WriteFile(file, []byte(formatLike(cfg, before, exists)), 0o644) != nil {
		return false
	}
	// A file the office made is no change of the worker's: git doesn't list it.
	if !exists {
		config.ExcludeFromGit(cwd, ".cursor/hooks.json")
	}
	return true
}

// RemoveCursorHooks takes a worker's hook entries out again, and the file with them when nothing
// else is in it.
func RemoveCursorHooks(cwd, workerID string) {
	cursorFiles.Lock()
	defer cursorFiles.Unlock()
	file := cursorHooksPath(cwd)
	cfg, hooks, text, _ := readCursorHooks(file)
	if cfg == nil || !hasCursorOffice(text) {
		return
	}
	stripCursor(hooks, workerID)
	cfg.setValue("hooks", hooks)
	shared := false
	for _, event := range hooks.keys {
		entries, _ := hooks.array(event)
		shared = shared || slices.ContainsFunc(entries, func(e json.RawMessage) bool { return isCursorOffice(e, "") })
	}
	original, hadOriginal := "", false
	if !shared {
		original, hadOriginal = cursorFiles.originals[file]
		delete(cursorFiles.originals, file)
	}
	onlyOurs := len(hooks.keys) == 0 && !slices.ContainsFunc(cfg.keys, func(k string) bool { return k != "version" && k != "hooks" })
	switch {
	case hadOriginal && sameJSON(original, cfg):
		_ = os.WriteFile(file, []byte(original), 0o644)
	case onlyOurs:
		if os.Remove(file) == nil {
			_ = os.Remove(filepath.Dir(file)) // only when the office's file was all it held
		}
	default:
		_ = os.WriteFile(file, []byte(formatLike(cfg, text, true)), 0o644)
	}
}

func sameJSON(text string, v any) bool {
	o, err := parseRawObj([]byte(text))
	return err == nil && jsonText(o, "") == jsonText(v, "")
}

// withoutCursorLaunchArgs drops launch flags the office sets itself, the ones that would take a
// worker out of its terminal or its folder, and the ones that skip Cursor's permission prompts.
func withoutCursorLaunchArgs(args []string) []string {
	skipValue := []string{"--model", "--workspace", "--worktree-base", "--output-format", "--new-session-id"}
	// These take a value only when one follows.
	skipOptional := []string{"--resume", "--worktree", "-w"}
	skipFlag := []string{"--force", "-f", "--yolo", "--trust", "--continue", "--print", "-p", "--list-models", "--stream-partial-output", "--skip-worktree-setup"}
	withValue := append(slices.Clone(skipValue), skipOptional...)
	var clean []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if slices.Contains(skipFlag, arg) {
			continue
		}
		if slices.Contains(withValue, arg) {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
			continue
		}
		if slices.ContainsFunc(withValue, func(f string) bool { return strings.HasPrefix(f, "--") && strings.HasPrefix(arg, f+"=") }) {
			continue
		}
		clean = append(clean, arg)
	}
	return clean
}

var cursorLogin = regexp.MustCompile(`(?i)Press any key to log in`)

var cursor = register(&Adapter{
	ID:      "cursor",
	Prepare: func(f Floor) any { return cursorSetup{Exe: f.Exe} },
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(cursorSetup)
		args := withoutCursorLaunchArgs(l.Args)
		AddCursorHooks(l.Cwd, s.Exe, l.Info.Id)
		// The office made this folder for it. Cursor's own permission prompts stay as they are.
		args = append(args, "--trust")
		// Its chat id is the first one its hooks name. A resumed chat keeps the model it had.
		if l.Resume != "" {
			args = append(args, "--resume="+l.Resume)
		} else if m := model(l.Info); m != "" {
			args = append(args, "--model", m)
		}
		if l.Prompt != "" {
			args = append(args, "--", l.Prompt)
		}
		return Plan{Args: args, RotateToken: true}, nil
	},
	Exited:     RemoveCursorHooks,
	TitleNoise: regexp.MustCompile(`(?i)^cursor( agent| cli)?$`),
	// A resumed chat fires no sessionStart, so it's idle as soon as it runs; the login screen is
	// read off its terminal.
	Blocked: func(text string, _ bool) string {
		if cursorLogin.MatchString(text) {
			return "Cursor isn't signed in on this machine — open the terminal and log in"
		}
		return ""
	},
})
