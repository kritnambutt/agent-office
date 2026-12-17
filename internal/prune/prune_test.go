package prune

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The same checkout the Node office's prune was compared against: one clean worktree, one with an
// unpushed commit, a branch whose worktree is gone, a worker's branch, a stray folder.
func TestPrune(t *testing.T) {
	dir := t.TempDir()
	git := func(at string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = at
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(dir, "init", "-q")
	git(dir, "commit", "-q", "--allow-empty", "-m", "init")
	wt := filepath.Join(dir, ".agent-office", "worktrees")
	git(dir, "worktree", "add", "-q", "-b", "office/ada-1a2b", filepath.Join(wt, "ada-1a2b"))
	git(dir, "worktree", "add", "-q", "-b", "office/bob-3c4d", filepath.Join(wt, "bob-3c4d"))
	git(filepath.Join(wt, "bob-3c4d"), "commit", "-q", "--allow-empty", "-m", "work")
	git(dir, "branch", "office/gone-5e6f")
	git(dir, "branch", "office/cy-0000")
	os.MkdirAll(filepath.Join(wt, "stray"), 0o755)
	os.WriteFile(filepath.Join(dir, ".agent-office", "workers.json"), []byte(`[{"name":"Cy","worktree":{"path":".agent-office/worktrees/cy","branch":"office/cy-0000"}}]`), 0o600)

	var out, errOut bytes.Buffer
	if code := Run([]string{dir}, dir, t.TempDir(), &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, want := range []string{
		"removed      office/ada-1a2b",
		"kept         office/bob-3c4d                  1 unpushed commit — --force removes it anyway",
		"kept         office/cy-0000                   Cy's",
		"removed      office/gone-5e6f",
		"removed      .agent-office/worktrees/stray    an empty workspace",
		"3 removed, 2 kept.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
	if code := Run([]string{"--nope"}, dir, "", &out, &errOut); code != 2 {
		t.Errorf("unknown option: exit %d", code)
	}
}
