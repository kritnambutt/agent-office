package providers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/shared"
)

// Pi: an extension the office writes and loads with --extension, so the person's own Pi login,
// settings, packages and extensions stay as they are. Each desk keeps its sessions in a folder of
// its own, so a worker never resumes another's conversation.

type piSetup struct{ Extension, DataDir string }

type piOptions struct {
	Extension, SessionDir, SessionID, Model, Effort, Prompt string
}

// piArgs is Pi's command line: the desk's own session folder and the office's extension.
func piArgs(extra []string, o piOptions) []string {
	values := []string{"--mode", "--session", "--session-dir", "--session-id", "--fork", "--export"}
	flags := []string{"--print", "-p", "--continue", "-c", "--resume", "-r", "--no-session"}
	if o.Model != "" {
		values = append(values, "--model")
	}
	// A provider-qualified model must override the configured provider too.
	if strings.Contains(o.Model, "/") {
		values = append(values, "--provider")
	}
	if o.Effort != "" {
		values = append(values, "--thinking")
	}
	var args []string
	for i := 0; i < len(extra); i++ {
		arg := extra[i]
		if arg == "--" {
			break
		}
		if slices.Contains(flags, arg) {
			continue
		}
		if slices.Contains(values, arg) {
			i++
			continue
		}
		if slices.ContainsFunc(values, func(name string) bool { return strings.HasPrefix(arg, name+"=") }) {
			continue
		}
		args = append(args, arg)
	}
	args = append(args, "--session-dir", o.SessionDir, "--extension", o.Extension)
	// Pi writes no session file until its first reply: --session-id resumes what it has, and also
	// reopens an unused desk with the same id.
	if o.SessionID != "" {
		args = append(args, "--session-id", o.SessionID)
	}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	if o.Effort != "" {
		args = append(args, "--thinking", o.Effort)
	}
	// Pi reads an argument starting with '@' as a file to include, even after --.
	if o.Prompt != "" {
		p := o.Prompt
		if strings.HasPrefix(p, "@") {
			p = " " + p
		}
		args = append(args, "--", p)
	}
	return args
}

var pi = register(&Adapter{
	ID: "pi",
	Prepare: func(f Floor) any {
		file := filepath.Join(f.DataDir, "agent-office-pi-extension.mjs")
		_ = writePrivate(file, shared.PiExtension)
		return piSetup{Extension: file, DataDir: f.DataDir}
	},
	Launch: func(l Launch) (Plan, error) {
		s, _ := l.Setup.(piSetup)
		dir := filepath.Join(s.DataDir, "pi-sessions", l.Info.Id)
		_ = os.MkdirAll(dir, 0o700)
		return Plan{Args: piArgs(l.Args, piOptions{Extension: s.Extension, SessionDir: dir, SessionID: l.Resume, Model: model(l.Info), Effort: effort(l.Info), Prompt: l.Prompt}), RotateToken: true}, nil
	},
	BootHint: "Open the terminal: complete Pi login or project setup",
})
