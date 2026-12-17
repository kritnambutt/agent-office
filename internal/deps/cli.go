package deps

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kritnambutt/hive-deck/internal/voice"
)

// Main is `agent-office deps`: what the office's features need on this computer, and installing it,
// from a terminal (the same list as Settings › Setup).
//
//	agent-office deps                  where everything stands
//	agent-office deps install all      installs everything missing that isn't optional
//	agent-office deps install <id>…    installs those
func Main(argv []string, dataDir string, stdout, stderr io.Writer) int {
	m := New(NewEnv(dataDir, voice.New(dataDir)))
	m.OnLog = func(id, line string) { fmt.Fprintf(stdout, "[%s] %s\n", id, line) }
	if len(argv) == 0 || argv[0] == "status" {
		status(m, stdout)
		return 0
	}
	if argv[0] != "install" || len(argv) < 2 {
		fmt.Fprintln(stderr, "usage: agent-office deps [status | install all | install <id>…]")
		return 2
	}
	if err := m.Install(argv[1:]...); err != nil {
		fmt.Fprintln(stderr, "deps:", err)
		return 1
	}
	if !m.Busy() {
		fmt.Fprintln(stdout, "Nothing to install.")
		return 0
	}
	for m.Busy() {
		time.Sleep(200 * time.Millisecond)
	}
	failed := 0
	for _, it := range m.items() {
		if it.Job != nil && it.Job.State == Failed {
			failed++
			fmt.Fprintf(stderr, "✕ %s: %s\n", it.Title, it.Job.Error)
		}
	}
	if failed > 0 {
		return 1
	}
	fmt.Fprintln(stdout, "✓ Done")
	return 0
}

func status(m *Manager, w io.Writer) {
	feature := ""
	for _, it := range m.List() {
		if it.Feature != feature {
			feature = it.Feature
			fmt.Fprintf(w, "\n%s\n", feature)
		}
		mark, what := "✕", it.Found.Note
		if it.Found.OK {
			mark, what = "✓", it.Found.Where
		} else if it.Optional {
			mark = "–"
		}
		how := ""
		switch {
		case it.Found.OK:
		case it.CanInstall:
			how = "  (agent-office deps install " + it.ID + ")"
		case it.OpenLabel != "":
			how = "  (" + strings.ToLower(it.OpenLabel) + " in Settings › Setup)"
		}
		fmt.Fprintf(w, "  %s %-24s %s%s\n", mark, it.Title, shorten(what), how)
	}
}

func shorten(p string) string {
	if home, _ := os.UserHomeDir(); home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}
