//go:build !windows

package workers

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A worker hired in a worktree of its own works there, is marked lost when it's deleted, comes
// back when it's rebuilt, and its worktree and branch go with it when it holds no work.
func TestWorktreeWorker(t *testing.T) {
	e := setup(t)
	gitIn(t, e.dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(e.dir, ".gitignore"), []byte(".agent-office/\n"), 0o644)
	gitIn(t, e.dir, "add", ".")
	gitIn(t, e.dir, "commit", "-qm", "first")
	rec := &recorder{}
	m := e.open(t, rec)
	defer m.Shutdown(false)

	info, err := m.Spawn(Hire{DeskID: "desk-1", By: "ada", Kind: "agent", Worktree: true})
	if err != "" {
		t.Fatal(err)
	}
	wt := info.Worktree
	slug := "pixel-" + info.Id[:4]
	if wt == nil || wt.Path != filepath.Join(".agent-office", "worktrees", slug) || wt.Branch != "office/"+slug || deref(wt.From) != "main" || wt.Base != gitIn(t, e.dir, "rev-parse", "HEAD") {
		t.Fatalf("worktree %+v", wt)
	}
	abs := filepath.Join(e.dir, wt.Path)
	if m.cwd(&info) != abs {
		t.Fatal(m.cwd(&info))
	}
	id := info.Id
	waitFor(t, "its screen", func() bool { return strings.Contains(rec.screenText(id), "fake agent ready") })
	if s := m.InspectWorktree(id); s == nil || !s.Exists || s.Dirty != 0 || s.Unpushed != 0 {
		t.Fatalf("inspect %+v", s)
	}

	// Deleted from under it: lost, and it won't start there.
	m.mu.Lock()
	w := m.workers[id]
	proc := w.proc
	w.proc = nil
	m.mu.Unlock()
	proc.Kill()
	os.RemoveAll(abs)
	if e := m.Resume(id, ""); !strings.Contains(e, "was deleted outside agent-office") {
		t.Fatalf("resume: %q", e)
	}
	if got, _ := m.Get(id); got.Lost == nil || got.Lost.Branch != protocol.LostBranchHere {
		t.Fatalf("lost %+v", got.Lost)
	}
	rebuilt, note, rerr := m.Rebuild(id)
	if !rebuilt || note != "" || rerr != "" {
		t.Fatal(rebuilt, note, rerr)
	}
	if got, _ := m.Get(id); got.Lost != nil || got.Status != "starting" {
		t.Fatalf("rebuilt %+v", got)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatal("not back")
	}
	if _, note, _ := m.Rebuild(id); note != "Pixel's worktree is already there" {
		t.Fatal(note)
	}

	// Work in it is kept when it goes home on its own say.
	os.WriteFile(filepath.Join(abs, "wip.txt"), []byte("x"), 0o644)
	gone, ok := m.Kill(id)
	if !ok {
		t.Fatal("not killed")
	}
	if note, err := m.SendHome(gone, "", ""); note != "Kept Pixel's worktree and branch office/"+slug+" — it has 1 uncommitted change" || err != "" {
		t.Fatal(note, err)
	}
	if note, err := m.SendHome(gone, worktrees.Worktree, ""); note != "Deleted Pixel's worktree and kept branch office/"+slug || err != "" {
		t.Fatal(note, err)
	}
	if !m.trees.HasBranch("office/" + slug) {
		t.Fatal("branch went")
	}

	// A branch of its own: sending home goes by that one, and takes the office's too.
	info, _ = m.Spawn(Hire{DeskID: "desk-2", By: "ada", Kind: "shell", Worktree: true})
	abs = filepath.Join(e.dir, info.Worktree.Path)
	gitIn(t, abs, "checkout", "-q", "-b", "fix-x")
	gone, _ = m.Kill(info.Id)
	note, serr := m.SendHome(gone, "", "")
	if note != "Deleted "+info.Name+"'s worktree and branch fix-x" || serr != "" {
		t.Fatal(note, serr)
	}
	if m.trees.HasBranch("fix-x") || m.trees.HasBranch(info.Worktree.Branch) {
		t.Fatal("branches stayed")
	}
}
