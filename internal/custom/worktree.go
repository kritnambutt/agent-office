package custom

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Marker is the file in each skill the office put in a worktree, so it knows which ones are its own.
const Marker = ".agent-office"

// SyncWorktree puts the set's skills in a worktree the office made, under .agents/skills where
// Codex, Antigravity, Gemini CLI and OpenCode look for a project's skills, and hides them from git.
// A skill the project has itself is left alone; one the office put there earlier and no longer has
// goes.
func SyncWorktree(worktree string, skills []Skill) error {
	dir := filepath.Join(worktree, ".agents", "skills")
	entries, _ := os.ReadDir(dir)
	keep := map[string]bool{}
	for _, s := range skills {
		keep[s.Name] = true
	}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(dir, e.Name(), Marker)); err == nil && !keep[e.Name()] {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	var ours []string
	for _, s := range skills {
		target := filepath.Join(dir, s.Name)
		if _, err := os.Stat(target); err == nil {
			if _, err := os.Stat(filepath.Join(target, Marker)); err != nil {
				continue // the project's own
			}
			_ = os.RemoveAll(target)
		}
		if err := writeSkill(target, s); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(target, Marker), []byte("Put here by Agent Office for its workers: not part of the project.\n"), 0o600); err != nil {
			return err
		}
		ours = append(ours, s.Name)
	}
	return exclude(worktree, ours)
}

// exclude adds the office's skills to the repository's info/exclude (one for all its worktrees),
// so they're never committed.
func exclude(worktree string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	out, err := exec.Command("git", "-C", worktree, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude").Output()
	if err != nil {
		return err
	}
	file := strings.TrimSpace(string(out))
	have, _ := os.ReadFile(file)
	lines := strings.Split(string(have), "\n")
	var add []string
	for _, name := range names {
		line := "/.agents/skills/" + name + "/"
		if !slices.Contains(lines, line) {
			add = append(add, line)
		}
	}
	if len(add) == 0 {
		return nil
	}
	text := string(have)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if !strings.Contains(text, "# Agent Office's skills for its workers") {
		text += "# Agent Office's skills for its workers\n"
	}
	text += strings.Join(add, "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(text), 0o644)
}
