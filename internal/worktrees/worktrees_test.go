package worktrees

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// The same cases as tests/worktrees.test.ts.

type fixture struct {
	t         *testing.T
	root, dir string
	github    string
}

func gitT(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newFixture is a project cloned from a bare origin, plus a second clone standing in for GitHub:
// whatever it pushes is a pull request merged there, which the project hasn't pulled.
func newFixture(t *testing.T) *fixture {
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	gitT(t, root, "init", "-q", "--bare", "-b", "main", origin)
	dir := filepath.Join(root, "project")
	gitT(t, root, "clone", "-q", origin, dir)
	gitT(t, dir, "checkout", "-q", "-b", "main")
	f := &fixture{t: t, root: root, dir: dir, github: filepath.Join(root, "github")}
	f.commit(dir, "a.txt")
	gitT(t, dir, "push", "-q", "-u", "origin", "main")
	gitT(t, root, "clone", "-q", origin, f.github)
	return f
}

func (f *fixture) git(args ...string) string { return gitT(f.t, f.dir, args...) }

func (f *fixture) commit(cwd, file string) string {
	if err := os.WriteFile(filepath.Join(cwd, file), []byte(file), 0o644); err != nil {
		f.t.Fatal(err)
	}
	gitT(f.t, cwd, "add", ".")
	gitT(f.t, cwd, "commit", "-qm", file)
	return gitT(f.t, cwd, "rev-parse", "HEAD")
}

func (f *fixture) merge(file string) string {
	gitT(f.t, f.github, "pull", "-q", "--ff-only")
	sha := f.commit(f.github, file)
	gitT(f.t, f.github, "push", "-q", "origin", "main")
	return sha
}

func create(t *testing.T, trees *Trees, slug string) Made {
	t.Helper()
	m, err := trees.Create(slug)
	if err != "" {
		t.Fatal(err)
	}
	return m
}

func TestStartsFromMergedPR(t *testing.T) {
	f := newFixture(t)
	stale := f.git("rev-parse", "HEAD")
	merged := f.merge("fix.txt")
	trees := New(f.dir, "")
	if got := f.git("rev-parse", "origin/main"); got != stale {
		t.Fatalf("origin/main before the fetch = %s", got)
	}
	if !trees.Stale() {
		t.Fatal("a first hire should wait on a fetch")
	}
	trees.Fetch()
	if got := f.git("rev-parse", "origin/main"); got != merged {
		t.Fatalf("origin/main after the fetch = %s, want %s", got, merged)
	}
	if trees.Stale() {
		t.Fatal("a burst of hires shares that fetch")
	}
	made := create(t, trees, "rex-1")
	if made.Base != merged || made.From != "main" || made.Note != "" {
		t.Fatalf("made = %+v", made)
	}
	if _, err := os.Stat(filepath.Join(f.dir, made.Path, "fix.txt")); err != nil {
		t.Fatal("the worktree has the merged fix")
	}
	if made.Path != filepath.Join(".agent-office", "worktrees", "rex-1") || made.Branch != "office/rex-1" {
		t.Fatalf("made = %+v", made)
	}
	if got := f.git("rev-parse", "HEAD"); got != stale {
		t.Fatal("the project's own checkout is left where it was")
	}
}

func TestAheadOfOrigin(t *testing.T) {
	f := newFixture(t)
	local := f.commit(f.dir, "wip.txt")
	trees := New(f.dir, "")
	trees.Fetch()
	made := create(t, trees, "rex-2")
	if made.Base != local || made.Note != "" {
		t.Fatalf("made = %+v", made)
	}
}

func TestBothMovedOn(t *testing.T) {
	f := newFixture(t)
	merged := f.merge("fix.txt")
	f.commit(f.dir, "wip1.txt")
	f.commit(f.dir, "wip2.txt")
	trees := New(f.dir, "")
	trees.Fetch()
	made := create(t, trees, "rex-3")
	if made.Base != merged || !regexp.MustCompile(`origin/main.*2 commits on main`).MatchString(made.Note) {
		t.Fatalf("made = %+v", made)
	}
}

func TestNoOrigin(t *testing.T) {
	f := newFixture(t)
	f.merge("fix.txt")
	f.git("remote", "set-url", "origin", filepath.Join(f.root, "nowhere.git"))
	trees := New(f.dir, "")
	trees.Fetch()
	if made := create(t, trees, "rex-4"); made.Base != f.git("rev-parse", "HEAD") {
		t.Fatalf("made = %+v", made)
	}
	f.git("remote", "remove", "origin")
	again := New(f.dir, "")
	if again.Stale() {
		t.Fatal("nothing to fetch from")
	}
	if made := create(t, again, "rex-5"); made.Base != f.git("rev-parse", "HEAD") {
		t.Fatalf("made = %+v", made)
	}
}

func TestDetachedHead(t *testing.T) {
	f := newFixture(t)
	f.git("checkout", "-q", "--detach")
	trees := New(f.dir, "")
	if trees.Stale() {
		t.Fatal("no branch to fetch")
	}
	made := create(t, trees, "rex-6")
	if made.Base != f.git("rev-parse", "HEAD") || made.From != "" {
		t.Fatalf("made = %+v", made)
	}
}

func TestRestoreFromOrigin(t *testing.T) {
	f := newFixture(t)
	trees := New(f.dir, "")
	made := create(t, trees, "rex-9")
	ref := Ref{Path: made.Path, Branch: made.Branch, Base: made.Base}
	abs := filepath.Join(f.dir, made.Path)
	f.commit(abs, "pushed.txt")
	gitT(t, abs, "push", "-q", "origin", made.Branch)
	pushed := gitT(t, abs, "rev-parse", "HEAD")
	if s := trees.BranchState(made.Branch); s != protocol.LostBranchHere {
		t.Fatal(s)
	}
	os.RemoveAll(abs)
	f.git("worktree", "prune")
	f.git("branch", "-D", made.Branch)
	if s := trees.BranchState(made.Branch); s != protocol.LostBranchOrigin {
		t.Fatal(s)
	}
	if from, err := trees.Restore(ref); from != protocol.LostBranchOrigin || err != "" {
		t.Fatal(from, err)
	}
	if gitT(t, abs, "rev-parse", "HEAD") != pushed || gitT(t, abs, "rev-parse", "--abbrev-ref", "HEAD") != made.Branch {
		t.Fatal("not back on its pushed branch")
	}
	// Checked out somewhere else already, it can't come back here: git says why.
	os.RemoveAll(abs)
	f.git("worktree", "prune")
	f.git("checkout", "-q", made.Branch)
	if _, err := trees.Restore(ref); !regexp.MustCompile(`already (checked out|used by worktree)`).MatchString(err) {
		t.Fatalf("restore = %q", err)
	}
}

func TestInspectAndRemove(t *testing.T) {
	f := newFixture(t)
	trees := New(f.dir, "")
	made := create(t, trees, "rex-10")
	ref := Ref{Path: made.Path, Branch: made.Branch, Base: made.Base}
	abs := filepath.Join(f.dir, made.Path)
	if s := trees.Inspect(ref, ""); !s.Exists || s.Dirty != 0 || s.Ahead != 0 || s.Unpushed != 0 || DescribeWork(s) != "" {
		t.Fatalf("fresh = %+v", s)
	}
	sha := f.commit(abs, "one.txt")
	os.WriteFile(filepath.Join(abs, "two.txt"), []byte("x"), 0o644)
	s := trees.Inspect(ref, "")
	if s.Dirty != 1 || s.Ahead != 1 || s.Unpushed != 1 || DescribeWork(s) != "1 uncommitted change, 1 unpushed commit" {
		t.Fatalf("worked = %+v %q", s, DescribeWork(s))
	}
	// Delivered by a merged pull request: not unpushed any more.
	if s := trees.Inspect(ref, sha); s.Unpushed != 0 || s.Ahead != 1 {
		t.Fatalf("landed = %+v", s)
	}
	if w := trees.WouldLose(made.Branch); w != "1 unpushed commit" {
		t.Fatal(w)
	}
	// A branch of its own, made after the office's.
	gitT(t, abs, "checkout", "-q", "-b", "fix-x")
	if b := trees.BranchOf(ref); b != "fix-x" {
		t.Fatal(b)
	}
	if !trees.MadeSince("fix-x", made.Branch) || trees.MadeSince("main", made.Branch) {
		t.Fatal("made since")
	}
	gitT(t, abs, "branch", "-m", "fix-y")
	if !trees.RenamedTo("fix-x", "fix-y") || trees.HasBranch("fix-x") {
		t.Fatal("renamed")
	}
	if err := trees.Remove(Ref{Path: made.Path, Branch: "fix-y", Base: made.Base, Made: made.Branch}, All); err != "" {
		t.Fatal(err)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) || trees.HasBranch("fix-y") {
		t.Fatal("not removed")
	}
	// The office's branch has nothing fix-y didn't: it goes with it.
	if trees.HasBranch(made.Branch) {
		t.Fatal("the office's branch stayed")
	}
}

func TestHomeOf(t *testing.T) {
	if h := HomeOf("/p/app", ""); h != "/p/app/.agent-office/worktrees" {
		t.Fatal(h)
	}
	if h := HomeOf("/p/app", "/p/app/.agent-office"); h != "/p/app/.agent-office/worktrees" {
		t.Fatal(h)
	}
	if h := HomeOf("/p/app", "/office/.agent-office/floors/app"); h != "/office/.agent-office/floors/app/worktrees" {
		t.Fatal(h)
	}
}

func TestGitError(t *testing.T) {
	if e := GitError(&Error{Stderr: "hint: a\nfatal: no such thing\n"}); e != "fatal: no such thing" {
		t.Fatal(e)
	}
}
