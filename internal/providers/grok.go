package providers

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Grok: its hooks live in a GROK_HOME of the office's own, so a worker never edits ~/.grok. It
// signs in with the person's own ~/.grok/auth.json, through GROK_AUTH_PATH.

// GrokEvents are Grok's hook events the office listens to.
var GrokEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Notification", "Stop", "StopFailure", "StopCancelled"}

type grokSetup struct {
	Home, Socket string
	// AuthPath is the person's own Grok sign-in, when there is one.
	AuthPath string
}

// writeGrokHome makes the GROK_HOME that carries only the office's hooks.
func writeGrokHome(f Floor) grokSetup {
	home := filepath.Join(f.DataDir, "grok-home")
	hooks := obj()
	for _, event := range GrokEvents {
		hooks.set(event, []any{obj("hooks", []any{obj("type", "command", "command", shellJoin(f.Exe, "hook", "grok", event), "timeout", 3)})})
	}
	_ = os.MkdirAll(filepath.Join(home, "hooks"), 0o700)
	_ = writePrivate(filepath.Join(home, "hooks", "agent-office.json"), jsonText(obj("hooks", hooks), "  "))
	s := grokSetup{Home: home, Socket: filepath.Join(f.DataDir, "grok-leader.sock")}
	user := os.Getenv("GROK_HOME")
	if user == "" {
		h, _ := os.UserHomeDir()
		user = filepath.Join(h, ".grok")
	}
	if auth := filepath.Join(user, "auth.json"); exists(auth) {
		s.AuthPath = auth
	}
	return s
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// withoutGrokLaunchArgs drops launch flags the office always sets itself, and the model, effort
// and session flags it may replace.
func withoutGrokLaunchArgs(args []string) []string {
	skipValue := []string{"--model", "-m", "--effort", "--reasoning-effort", "--session-id", "-s", "--resume", "-r", "--leader-socket"}
	skipFlag := []string{"--no-alt-screen", "--trust", "--continue", "-c", "--fullscreen", "--minimal"}
	var clean []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if slices.Contains(skipFlag, arg) {
			continue
		}
		if slices.Contains(skipValue, arg) {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
			continue
		}
		if hasAnyPrefix(arg, "--model=", "--effort=", "--reasoning-effort=", "--session-id=", "--resume=", "--leader-socket=") ||
			(strings.HasPrefix(arg, "-m") && len(arg) > 2 && arg != "-minimal") {
			continue
		}
		clean = append(clean, arg)
	}
	return clean
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(s, p) })
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

var grok = register(&Adapter{
	ID:      "grok",
	Prepare: func(f Floor) any { return writeGrokHome(f) },
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(grokSetup)
		args := append(withoutGrokLaunchArgs(l.Args), "--no-alt-screen", "--trust", "--leader-socket", s.Socket)
		if l.Resume != "" {
			args = append(args, "--resume", l.Resume)
		} else {
			if deref(l.Info.SessionId) == "" {
				id := newUUID()
				l.Info.SessionId = &id
			}
			args = append(args, "--session-id", *l.Info.SessionId)
			if m := model(l.Info); m != "" {
				args = append(args, "--model", m)
			}
			if e := effort(l.Info); e != "" {
				args = append(args, "--effort", e)
			}
		}
		if l.Prompt != "" {
			args = append(args, "--", l.Prompt)
		}
		env := map[string]string{"GROK_HOME": s.Home}
		if s.AuthPath != "" {
			env["GROK_AUTH_PATH"] = s.AuthPath
		}
		return Plan{Args: args, RotateToken: true, Env: env}, nil
	},
	BootHint:   "Open the terminal: complete login if Grok asks",
	TitleNoise: regexp.MustCompile(`(?i)^grok( build)?$`),
})
