package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Muse Code: its settings and hooks live in XDG dirs of the office's own, so a worker never edits
// ~/.config/muse. Its sign-in is linked from the person's own muse dir.

// MuseEvents are Muse's hook events the office listens to.
var MuseEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "Notification", "PermissionRequest", "Stop", "StopFailure"}

type museHome struct {
	Home, ConfigHome, DataHome, StateHome string
}

var museID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// userMuseDefaults are the provider and model the person's own Muse settings pick.
func userMuseDefaults(dir string) (provider, model string) {
	if dir == "" {
		return "", ""
	}
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return "", ""
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return "", ""
	}
	if p, _ := raw["provider"].(string); p == "meta" || p == "echo" || p == "local" {
		provider = p
	}
	if m, _ := raw["model"].(string); utf16Len(m) > 0 && utf16Len(m) <= 128 && museID.MatchString(m) {
		model = m
	}
	return provider, model
}

func linkAuth(src, dest string) {
	if _, err := os.Lstat(dest); err == nil {
		return
	}
	if os.Symlink(src, dest) == nil {
		return
	}
	// Login still happens in the TUI when it's missing.
	if data, err := os.ReadFile(src); err == nil {
		_ = os.WriteFile(dest, data, 0o600)
	}
}

// writeMuseHome makes the XDG tree that carries only the office's Muse settings and hooks.
func writeMuseHome(f Floor, userDir string) museHome {
	home := filepath.Join(f.DataDir, "muse-home")
	h := museHome{Home: home, ConfigHome: filepath.Join(home, "config"), DataHome: filepath.Join(home, "share"), StateHome: filepath.Join(home, "state")}
	configDir := filepath.Join(h.ConfigHome, "muse")
	for _, d := range []string{configDir, h.DataHome, h.StateHome} {
		_ = os.MkdirAll(d, 0o700)
	}
	hooks := obj()
	for _, event := range MuseEvents {
		hooks.set(event, []any{obj("hooks", []any{obj("type", "command", "command", shellJoin(f.Exe, "hook", "muse", event), "timeout", 3)})})
	}
	provider, model := userMuseDefaults(userDir)
	if provider == "" {
		provider = "meta"
	}
	settings := obj("schema_version", 1, "provider", provider)
	if model != "" {
		settings.set("model", model)
	}
	settings.set("hooks", hooks)
	_ = writePrivate(filepath.Join(configDir, "settings.json"), jsonText(settings, "  "))
	if userDir != "" {
		if auth := filepath.Join(userDir, "auth.json"); exists(auth) {
			linkAuth(auth, filepath.Join(configDir, "auth.json"))
		}
	}
	return h
}

// withoutMuseLaunchArgs drops launch flags the office always sets itself, and the model, effort
// and session flags it may replace.
func withoutMuseLaunchArgs(args []string) []string {
	skipValue := []string{"--model", "--reasoning-effort", "--provider", "--workspace", "--worktree", "--worktree-base", "--worktree-existing", "--approval-mode", "--permission-profile", "--sandbox-network"}
	skipFlag := []string{"--trust-workspace", "--yolo", "--disable-approval", "--disable-sandbox", "--disable-write", "--disable-shell", "--last", "-w"}
	skipCommand := []string{"resume", "exec", "serve"}
	takesValue := func(i int) bool { return i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") }
	var clean []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if slices.Contains(skipFlag, arg) || slices.Contains(skipCommand, arg) {
			if slices.Contains(skipCommand, arg) && takesValue(i) {
				i++
			}
			continue
		}
		if slices.Contains(skipValue, arg) {
			if takesValue(i) {
				i++
			}
			continue
		}
		if hasAnyPrefix(arg, "--model=", "--reasoning-effort=", "--provider=", "--workspace=", "--worktree=", "--approval-mode=") {
			continue
		}
		clean = append(clean, arg)
	}
	return clean
}

var muse = register(&Adapter{
	ID: "muse",
	Prepare: func(f Floor) any {
		config := os.Getenv("XDG_CONFIG_HOME")
		if config == "" {
			h, _ := os.UserHomeDir()
			config = filepath.Join(h, ".config")
		}
		user := filepath.Join(config, "muse")
		if !exists(user) {
			user = ""
		}
		return writeMuseHome(f, user)
	},
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(museHome)
		args := append(withoutMuseLaunchArgs(l.Args), "--trust-workspace")
		plan := Plan{RotateToken: true, Env: map[string]string{"XDG_CONFIG_HOME": s.ConfigHome, "XDG_DATA_HOME": s.DataHome, "XDG_STATE_HOME": s.StateHome}}
		if l.Resume != "" {
			args = append(args, "resume", l.Resume)
			// Muse's resume takes no prompt on its command line: it's typed in after SessionStart.
			plan.PendingPrompt = l.Prompt
		} else {
			if m := model(l.Info); m != "" {
				args = append(args, "--model", m)
			}
			if e := effort(l.Info); e != "" {
				args = append(args, "--reasoning-effort", e)
			}
			if l.Prompt != "" {
				args = append(args, "--", l.Prompt)
			}
		}
		plan.Args = args
		return plan, nil
	},
	BootHint:   "Open the terminal: complete login if Muse asks",
	TitleNoise: regexp.MustCompile(`(?i)^muse( code)?$`),
})
