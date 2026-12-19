package providers

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/kritnambutt/hive-deck/internal/config"
)

// Antigravity CLI (`agy`) reads hooks.json from `.agents/` in the folder it runs in and from
// ~/.gemini/config, which the office never touches, so the office's entry goes in the worker's own
// folder for as long as a worker runs there. The entry is the same text the Node office writes, so
// either office's workers report through it: its commands run "$AGENT_OFFICE_NODE"
// "$AGENT_OFFICE_AGY_HOOK" <event>, which for this office is /bin/sh and a script that runs
// `<exe> hook antigravity <event>`.

// AntigravityEvents are agy's hook events the office listens to. PreInvocation runs before every
// model call: only a turn's first is a prompt. PostInvocation, after every model call, is the Go
// office's own (the Node office leaves it out): it ends a step in the event log and has the
// worker's transcript read for what the call spent. The Node office's helper answers it with {}
// and posts nothing, so a worker of either office runs with this hooks.json.
var AntigravityEvents = []string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "Stop", "PostInvocation"}

// The hook's name in hooks.json.
const agyHookName = "agent-office"

type antigravitySetup struct{ Script string }

// agyHandler is one handler for event. Outside the office (no helper in the environment) it does
// nothing. A PreToolUse hook must print nothing at all: any JSON, even {}, is a decision on the
// tool call, and agy's own permission prompts are to stay as they'd be without the office.
func agyHandler(event string) any {
	// Read stdin first even when doing nothing: exiting before agy has written it breaks its pipe.
	quiet := "cat > /dev/null; echo '{}'"
	if event == "PreToolUse" {
		quiet = "cat > /dev/null"
	}
	return obj("type", "command", "command", `if [ -n "$AGENT_OFFICE_AGY_HOOK" ]; then "$AGENT_OFFICE_NODE" "$AGENT_OFFICE_AGY_HOOK" `+event+`; else `+quiet+`; fi`, "timeout", 5)
}

// AntigravityHookSpec is the office's named hook as hooks.json holds it: tool events are grouped
// under a matcher, the others are flat.
func AntigravityHookSpec() any {
	spec := obj()
	for _, event := range AntigravityEvents {
		if strings.HasSuffix(event, "ToolUse") {
			spec.set(event, []any{obj("matcher", "*", "hooks", []any{agyHandler(event)})})
		} else {
			spec.set(event, []any{agyHandler(event)})
		}
	}
	return spec
}

var agyUsing = struct {
	sync.Mutex
	// The workers running in each folder whose hooks.json has the office's entry.
	m map[string]map[string]bool
}{m: map[string]map[string]bool{}}

func agyHooksPath(cwd string) string { return filepath.Join(cwd, ".agents", "hooks.json") }

// readHooksFile is a folder's hooks file: nil, false when there's none, nil, true for one the office
// can't read (it's left as it is).
func readHooksFile(file string) (o *rawObj, text string, exists bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", false
		}
		return nil, "", true
	}
	o, err = parseRawObj(data)
	if err != nil {
		return nil, string(data), true
	}
	return o, string(data), true
}

// AddAntigravityHooks puts the office's hook in .agents/hooks.json of the folder a worker runs in,
// next to whatever hooks the project has there. Its commands only speak for a worker of the office
// (they go by its environment), so one entry serves every worker in the folder. Says whether it's
// in: a hooks.json the office can't read is left as it is.
func AddAntigravityHooks(cwd, workerID string) bool {
	agyUsing.Lock()
	defer agyUsing.Unlock()
	file := agyHooksPath(cwd)
	cfg, _, exists := readHooksFile(file)
	if exists && cfg == nil {
		return false
	}
	made := !exists
	if made {
		cfg = newRawObj()
	}
	cfg.setValue(agyHookName, AntigravityHookSpec())
	if os.MkdirAll(filepath.Dir(file), 0o755) != nil || os.WriteFile(file, []byte(indented(cfg, "  ")+"\n"), 0o644) != nil {
		return false
	}
	// A file the office made is no change of the worker's: git doesn't list it.
	if made {
		config.ExcludeFromGit(cwd, ".agents/hooks.json")
	}
	if agyUsing.m[file] == nil {
		agyUsing.m[file] = map[string]bool{}
	}
	agyUsing.m[file][workerID] = true
	return true
}

// RemoveAntigravityHooks: a worker's run in cwd is over. The office's hook comes out once no worker
// there needs it, and the file with it when it held nothing else.
func RemoveAntigravityHooks(cwd, workerID string) {
	agyUsing.Lock()
	defer agyUsing.Unlock()
	file := agyHooksPath(cwd)
	if ws := agyUsing.m[file]; ws != nil {
		delete(ws, workerID)
		if len(ws) > 0 {
			return
		}
	}
	delete(agyUsing.m, file)
	cfg, _, _ := readHooksFile(file)
	if cfg == nil || !cfg.has(agyHookName) {
		return
	}
	cfg.del(agyHookName)
	if len(cfg.keys) > 0 {
		_ = os.WriteFile(file, []byte(indented(cfg, "  ")+"\n"), 0o644)
		return
	}
	if os.Remove(file) == nil {
		_ = os.Remove(filepath.Dir(file)) // only when the office's file was all it held
	}
}

// writeAntigravityHook writes the script the hook commands run.
func writeAntigravityHook(f Floor) string {
	file := filepath.Join(f.DataDir, "agent-office-antigravity-hook.sh")
	_ = writePrivate(file, "#!/bin/sh\nexec "+shellJoin(f.Exe, "hook", "antigravity")+" \"$@\"\n")
	return file
}

var antigravity = register(&Adapter{
	ID:      "antigravity",
	Prepare: func(f Floor) any { return antigravitySetup{Script: writeAntigravityHook(f)} },
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(antigravitySetup)
		AddAntigravityHooks(l.Cwd, l.Info.Id)
		args := l.Args
		if m := model(l.Info); m != "" {
			// Its list gives one id per effort; the office lists each model once (antigravity_models.go).
			args = append(args, "--model", AntigravityModel(m, effort(l.Info)))
		}
		if e := effort(l.Info); e != "" {
			args = append(args, "--effort", e)
		}
		// Its conversation id is the first one its hooks name.
		if l.Resume != "" {
			args = append(args, "--conversation", l.Resume)
		}
		if l.Prompt != "" {
			args = append(args, "--prompt-interactive", l.Prompt)
		}
		// The hook commands find the helper, and what to run it with, in the worker's environment.
		return Plan{Args: args, RotateToken: true, Env: map[string]string{"AGENT_OFFICE_AGY_HOOK": s.Script, "AGENT_OFFICE_NODE": "/bin/sh"}}, nil
	},
	Exited:     RemoveAntigravityHooks,
	TitleNoise: regexp.MustCompile(`(?i)^(agy|antigravity)( cli)?$`),
})
