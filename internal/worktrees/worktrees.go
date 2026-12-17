// Package worktrees is the git plumbing for the worktrees the office makes for its workers:
// hiring one in a worktree of its own, keeping it from going stale, putting one back that was
// deleted from under a worker, and what becomes of it when the worker goes home
// (src/server/worktrees.ts).
package worktrees

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// Dir is where the office keeps its workers' worktrees, relative to the project.
var Dir = filepath.Join(".agent-office", "worktrees")

// BranchPrefix starts the branches the office makes: office/<worker>-<id>.
const BranchPrefix = "office/"

const (
	// A fetch this recent is fresh enough for the next worktree: a burst of hires shares one.
	fetchFresh   = 15 * time.Second
	fetchTimeout = 15 * time.Second
	syncTimeout  = 20 * time.Second
	gitTimeout   = 60 * time.Second
)

// Ref is a worker's worktree as git needs it.
type Ref struct {
	// Path is the folder relative to the project dir; "" for a branch whose worktree is already gone.
	Path   string
	Branch string
	// Base is the commit it was branched from, when known.
	Base string
	// Made is the branch the office made for it, when the worker has since switched to Branch, one of its own.
	Made string
}

// RefOf is a worker's worktree as WorkerInfo keeps it.
func RefOf(wt *protocol.WorkerInfoWorktree) Ref {
	if wt == nil {
		return Ref{}
	}
	r := Ref{Path: wt.Path, Branch: wt.Branch, Base: wt.Base}
	if wt.Made != nil {
		r.Made = *wt.Made
	}
	return r
}

// Made is a worktree just made: From is the branch the project was on, which its pull request
// targets, and Note says when commits the project has were left out of it.
type Made struct {
	Path, Branch, Base, From, Note string
}

// Trees is one project's worktrees.
type Trees struct {
	dir string
	// root is the project dir with symlinks resolved, so it compares with the paths git prints.
	root string
	// Home is where the worktrees go (see HomeOf).
	Home string

	mu        sync.Mutex
	fetchedAt time.Time
	fetching  chan struct{}
	// The last fetch's error, so the office's log says it once rather than on every hire.
	fetchError string
}

// New is the worktrees of the project in dir, whose floor keeps its data in dataDir.
func New(dir, dataDir string) *Trees {
	return &Trees{dir: dir, root: real(dir), Home: HomeOf(dir, dataDir)}
}

// HomeOf is where a project's worktrees go: its .agent-office/worktrees, unless its floor keeps
// its data outside the project, in the office's folder: then in a worktrees folder there, so the
// project itself gets none.
func HomeOf(dir, dataDir string) string {
	if dataDir != "" {
		d, _ := filepath.Abs(dir)
		data, _ := filepath.Abs(dataDir)
		if rel, err := filepath.Rel(d, data); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.Join(data, "worktrees")
		}
	}
	return filepath.Join(dir, Dir)
}

// Create makes a new branch office/<slug> and its worktree, from the latest of the branch the
// project is on (see startPoint). It returns what went wrong as a string.
func (t *Trees) Create(slug string) (Made, string) {
	from := t.CurrentBranch()
	base, note, err := t.startPoint(from)
	if err == nil {
		abs := filepath.Join(t.Home, slug)
		rel, _ := filepath.Rel(t.dir, abs)
		branch := BranchPrefix + slug
		if _, err = t.gitSync(t.dir, "worktree", "add", "-b", branch, abs, base); err == nil {
			return Made{Path: rel, Branch: branch, Base: base, From: from, Note: note}, ""
		}
	}
	return Made{}, "Could not create a git worktree: " + GitError(err)
}

// Stale says whether a worktree made now would wait on a fetch first (see Fetch).
func (t *Trees) Stale() bool {
	t.mu.Lock()
	fetching, fresh := t.fetching != nil, time.Since(t.fetchedAt) < fetchFresh
	t.mu.Unlock()
	if fetching {
		return true
	}
	return !fresh && t.CurrentBranch() != "" && t.hasOrigin()
}

// Fetch brings origin's copy of the branch the project is on up to date, so the next worktree
// starts from what's really there (a pull request merged since, say) rather than from a checkout
// nobody pulled. It returns either way: offline, or with no origin, worktrees start from what's
// here. A burst of hires shares one fetch.
func (t *Trees) Fetch() {
	t.mu.Lock()
	if ch := t.fetching; ch != nil {
		t.mu.Unlock()
		<-ch
		return
	}
	if time.Since(t.fetchedAt) < fetchFresh {
		t.mu.Unlock()
		return
	}
	ch := make(chan struct{})
	t.fetching = ch
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.fetching = nil
		close(ch)
		t.mu.Unlock()
	}()
	from := t.CurrentBranch()
	if from == "" || !t.hasOrigin() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "fetch", "--quiet", "--no-tags", "origin", from)
	cmd.Dir = t.dir
	// Never stop to ask for a password: there's nobody at the office's terminal to type it.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	why := ""
	if err != nil {
		// Its first complaint says what's wrong; the last line is advice about access rights.
		for _, l := range strings.Split(stderr.String(), "\n") {
			if strings.HasPrefix(l, "fatal:") || strings.HasPrefix(l, "error:") {
				why = l
				break
			}
		}
		if why == "" {
			why = GitError(&Error{Stderr: stderr.String(), Err: err})
		}
	}
	t.mu.Lock()
	if why != "" && why != t.fetchError {
		log.Printf("agent-office: couldn't fetch origin/%s in %s, so new worktrees start from what's here: %s", from, t.dir, why)
	}
	t.fetchError = why
	t.fetchedAt = time.Now()
	t.mu.Unlock()
}

func (t *Trees) hasOrigin() bool {
	out, err := t.gitSync(t.dir, "remote", "get-url", "origin")
	return err == nil && out != ""
}

// startPoint is where a worktree starts: origin's copy of from, which its pull request goes to, so
// it has every PR merged there even if nobody pulled them into the project. HEAD instead when it
// already has all of that (it's ahead with commits not pushed yet), or when origin doesn't have
// the branch.
func (t *Trees) startPoint(from string) (base, note string, err error) {
	head, err := t.gitSync(t.dir, "rev-parse", "HEAD")
	if err != nil || from == "" {
		return head, "", err
	}
	remote, err := t.gitSync(t.dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+from+"^{commit}")
	if err != nil {
		return head, "", nil
	}
	if t.isAncestor(remote, head) {
		return head, "", nil
	}
	if t.isAncestor(head, remote) {
		return remote, "", nil
	}
	// Both moved on: the PR goes to origin's, so start there and say what's left behind.
	count, err := t.gitSync(t.dir, "rev-list", "--count", head, "--not", remote)
	if err != nil {
		return "", "", err
	}
	n, _ := strconv.Atoi(count)
	return remote, fmt.Sprintf("starts from origin/%s, without the %d commit%s on %s that origin doesn't have", from, n, plural(n), from), nil
}

func (t *Trees) isAncestor(a, b string) bool {
	_, err := t.gitSync(t.dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// CurrentBranch is the branch the project is on, or "" when HEAD is detached.
func (t *Trees) CurrentBranch() string {
	b, err := t.gitSync(t.dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || b == "HEAD" {
		return ""
	}
	return b
}

// BranchOf is the branch a worktree is on now, which may be one the worker made itself; "" when
// HEAD is detached (mid-rebase, say) or the folder is gone.
func (t *Trees) BranchOf(wt Ref) string {
	if wt.Path == "" {
		return ""
	}
	abs := filepath.Join(t.dir, wt.Path)
	if !exists(abs) {
		return ""
	}
	b, _ := t.git(abs, "rev-parse", "--abbrev-ref", "HEAD")
	if b == "HEAD" {
		return ""
	}
	return b
}

// MadeSince says whether branch was made since than was, going by the first line of each one's
// reflog: a worker's own branch, made after the office made it one. False when git can't say.
func (t *Trees) MadeSince(branch, than string) bool {
	a, okA := t.createdAt(branch)
	b, okB := t.createdAt(than)
	return okA && okB && a >= b
}

var createdRe = regexp.MustCompile(`@\{(\d+)\} branch: Created from `)

// createdAt is when a branch was made (seconds), while its reflog still starts there.
func (t *Trees) createdAt(branch string) (int64, bool) {
	out, _ := t.git(t.dir, "log", "-g", "--date=unix", "--format=%gd %gs", "refs/heads/"+branch, "--")
	lines := nonEmpty(out)
	if len(lines) == 0 {
		return 0, false
	}
	m := createdRe.FindStringSubmatch(lines[len(lines)-1])
	if m == nil {
		return 0, false
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return n, true
}

// BranchState is where a branch still is: in the project, only on origin (it was pushed), or nowhere.
func (t *Trees) BranchState(branch string) protocol.LostBranch {
	has := func(ref string) bool {
		_, err := t.gitSync(t.dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		return err == nil
	}
	switch {
	case has("refs/heads/" + branch):
		return protocol.LostBranchHere
	case has("refs/remotes/origin/" + branch):
		return protocol.LostBranchOrigin
	}
	return protocol.LostBranchGone
}

// Restore puts back a worktree whose folder was deleted outside the office, where it was: on its
// branch while that's still here, else on origin's copy of it, else on the branch made again from
// where it started (Base, or HEAD when even that commit is gone). It says which, or what went wrong.
func (t *Trees) Restore(wt Ref) (protocol.LostBranch, string) {
	if wt.Path == "" {
		return "", "it has no folder to put back"
	}
	abs := filepath.Join(t.dir, wt.Path)
	// Git still lists the deleted folder, and won't check its branch out anywhere else while it does.
	if _, err := t.git(t.dir, "worktree", "prune"); err != nil {
		return "", GitError(err)
	}
	from := t.BranchState(wt.Branch)
	var err error
	switch from {
	case protocol.LostBranchHere:
		_, err = t.git(t.dir, "worktree", "add", abs, wt.Branch)
	case protocol.LostBranchOrigin:
		_, err = t.git(t.dir, "worktree", "add", "-b", wt.Branch, abs, "refs/remotes/origin/"+wt.Branch)
	default:
		base := "HEAD"
		if wt.Base != "" {
			if _, e := t.git(t.dir, "cat-file", "-e", wt.Base+"^{commit}"); e == nil {
				base = wt.Base
			}
		}
		_, err = t.git(t.dir, "worktree", "add", "-b", wt.Branch, abs, base)
	}
	if err != nil {
		return "", GitError(err)
	}
	return from, ""
}

// HasBranch says whether a branch is still there: not once it's deleted, or renamed (git branch -m).
func (t *Trees) HasBranch(branch string) bool {
	_, err := t.git(t.dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// RenamedTo says whether from was renamed to branch (git branch -m), going by the reflog that
// moved along with it.
func (t *Trees) RenamedTo(from, branch string) bool {
	out, _ := t.git(t.dir, "log", "-g", "--format=%gs", "refs/heads/"+branch, "--")
	want := "Branch: renamed refs/heads/" + from + " to refs/heads/" + branch
	for _, l := range strings.Split(out, "\n") {
		if l == want {
			return true
		}
	}
	return false
}

// WouldLose is what deleting branch would lose that no remote, the project's checkout or the
// besides branches have, as DescribeWork says it; "" when nothing.
func (t *Trees) WouldLose(branch string, besides ...string) string {
	var s protocol.WorktreeState
	args := append([]string{"rev-list", "--count", branch, "--not", "HEAD", "--remotes"}, besides...)
	if n, err := t.count(t.dir, append(args, "--")...); err != nil {
		e := GitError(err)
		s.Error = &e
	} else {
		s.Unpushed = n
	}
	return DescribeWork(s)
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// Inspect is what a worktree holds: uncommitted changes, commits since it was made, and the
// commits only it has. landed is a commit already delivered (the head of its merged pull
// request): it and the commits before it don't count as unpushed, even once GitHub has deleted
// the branch.
func (t *Trees) Inspect(wt Ref, landed string) protocol.WorktreeState {
	abs := ""
	if wt.Path != "" {
		abs = filepath.Join(t.dir, wt.Path)
	}
	s := protocol.WorktreeState{Exists: abs != "" && exists(abs)}
	fail := func(err error) protocol.WorktreeState {
		e := GitError(err)
		s.Error = &e
		return s
	}
	if s.Exists {
		out, err := t.git(abs, "status", "--porcelain")
		if err != nil {
			return fail(err)
		}
		s.Dirty = float64(len(nonEmpty(out)))
	}
	// A commit this checkout never fetched (GitHub updated the branch itself) can't be left out.
	known := false
	if shaRe.MatchString(landed) {
		_, err := t.git(t.dir, "cat-file", "-e", landed+"^{commit}")
		known = err == nil
	}
	// The office's own branch, when the worker has moved to another, holds its work too.
	heads := []string{wt.Branch}
	if wt.Made != "" && wt.Made != wt.Branch && t.HasBranch(wt.Made) {
		heads = append(heads, wt.Made)
	}
	// On no remote and not in the project's own checkout either: what deleting the branch would lose.
	args := append(append([]string{"rev-list", "--count"}, heads...), "--not", "HEAD", "--remotes")
	if known {
		args = append(args, landed)
	}
	unpushed, err := t.count(t.dir, args...)
	if err != nil {
		return fail(err)
	}
	s.Unpushed = unpushed
	base := wt.Base
	if base == "" {
		base = "HEAD"
	}
	ahead, err := t.count(t.dir, append(append([]string{"rev-list", "--count"}, heads...), "--not", base)...)
	if err != nil {
		ahead = unpushed
	}
	s.Ahead = ahead
	return s
}

// Cleanup is what becomes of a worktree: its folder goes ("worktree"), or its branch too ("all").
type Cleanup string

const (
	Keep     Cleanup = "keep"
	Worktree Cleanup = "worktree"
	All      Cleanup = "all"
)

// Remove deletes the worktree folder, and the branch too for All. It returns what went wrong, if anything.
func (t *Trees) Remove(wt Ref, cleanup Cleanup) string {
	if wt.Path != "" {
		abs := filepath.Join(t.dir, wt.Path)
		if exists(abs) {
			if _, err := t.git(t.dir, "worktree", "remove", "--force", "--force", abs); err != nil {
				// Git won't (a lock, a submodule), but it is the office's own folder: take it out ourselves.
				if !t.Owns(abs) {
					return GitError(err)
				}
				if err := os.RemoveAll(abs); err != nil {
					return err.Error()
				}
			}
		}
	}
	// Forget worktrees whose folders are gone: this one, and any someone rm -rf'd by hand.
	if _, err := t.git(t.dir, "worktree", "prune"); err != nil {
		return GitError(err)
	}
	if cleanup == All {
		// The office's own branch, left behind when the worker made one of its own: it goes too,
		// unless it has commits that no remote, the project's checkout or that one has.
		made := wt.Made != "" && wt.Made != wt.Branch && t.WouldLose(wt.Made, wt.Branch) == ""
		if _, err := t.git(t.dir, "branch", "-D", wt.Branch); err != nil {
			return GitError(err)
		}
		if made {
			_, _ = t.git(t.dir, "branch", "-D", wt.Made)
		}
	}
	return ""
}

// Owns says whether abs is a folder inside the worktrees folder (Home), the only place Trees
// deletes on its own.
func (t *Trees) Owns(abs string) bool {
	return within(real(t.Home), real(abs))
}

func (t *Trees) count(dir string, args ...string) (float64, error) {
	out, err := t.git(dir, args...)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(out)
	return float64(n), err
}

func (t *Trees) gitSync(dir string, args ...string) (string, error) {
	return run(dir, syncTimeout, args)
}

func (t *Trees) git(dir string, args ...string) (string, error) {
	return run(dir, gitTimeout, args)
}

// Error is git's failure, with what it printed.
type Error struct {
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	if s := strings.TrimSpace(e.Stderr); s != "" {
		return s
	}
	return e.Err.Error()
}

func run(dir string, timeout time.Duration, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", &Error{Stderr: stderr.String(), Err: err}
	}
	return strings.TrimSpace(stdout.String()), nil
}

// GitError is the last line git printed, which is the one that says what's wrong.
func GitError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	var ge *Error
	if errors.As(err, &ge) {
		msg = ge.Error()
	}
	if lines := nonEmpty(strings.TrimSpace(msg)); len(lines) > 0 {
		return lines[len(lines)-1]
	}
	return "git failed"
}

// DescribeWork is why deleting this would lose something ("2 uncommitted changes, 1 unpushed
// commit"), or "" when it wouldn't.
func DescribeWork(s protocol.WorktreeState) string {
	if s.Error != nil {
		return "could not check it (" + *s.Error + ")"
	}
	var parts []string
	if n := int(s.Dirty); n > 0 {
		parts = append(parts, fmt.Sprintf("%d uncommitted change%s", n, plural(n)))
	}
	if n := int(s.Unpushed); n > 0 {
		parts = append(parts, fmt.Sprintf("%d unpushed commit%s", n, plural(n)))
	}
	return strings.Join(parts, ", ")
}

// WorkspaceOf is where a worker works: its worktree, or for a worker across repositories the
// workspace folder its worktrees are in. Relative to its floor's dir; "" for the floor's own checkout.
func WorkspaceOf(info *protocol.WorkerInfo) string {
	if info.Worktree == nil {
		return ""
	}
	if len(info.Repos) > 0 {
		return filepath.Dir(info.Worktree.Path)
	}
	return info.Worktree.Path
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func nonEmpty(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	a, _ := filepath.Abs(p)
	return a
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Listed is a worktree under the worktrees folder, as git lists it: Path is relative to the
// project, Branch "" when it's detached at Head.
type Listed struct {
	Path, Branch, Head string
}

// List is what the office has made in this project: the worktrees under its worktrees folder,
// every office/* branch, the folders there git doesn't list as worktrees (strays), and this
// project's office/* branches checked out somewhere else (elsewhere, branch to folder).
func (t *Trees) List() (trees []Listed, branches, strays []string, elsewhere map[string]string, err error) {
	home := real(t.Home)
	elsewhere = map[string]string{}
	out, err := t.git(t.dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	cur, abs := -1, ""
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			abs, cur = real(strings.TrimPrefix(line, "worktree ")), -1
			if within(home, abs) {
				rel, _ := filepath.Rel(t.root, abs)
				trees = append(trees, Listed{Path: rel})
				cur = len(trees) - 1
			}
		case cur >= 0 && strings.HasPrefix(line, "HEAD "):
			trees[cur].Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			branch := strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
			if cur >= 0 {
				trees[cur].Branch = branch
			} else if strings.HasPrefix(branch, BranchPrefix) {
				elsewhere[branch] = abs
			}
		}
	}
	refs, err := t.git(t.dir, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+BranchPrefix)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for _, b := range strings.Split(refs, "\n") {
		if b != "" {
			branches = append(branches, b)
		}
	}
	entries, _ := os.ReadDir(home)
	for _, e := range entries {
		p := filepath.Join(home, e.Name())
		if !e.IsDir() {
			continue
		}
		known := false
		for _, w := range trees {
			k := filepath.Join(t.root, w.Path)
			if k == p || within(p, k) {
				known = true
				break
			}
		}
		if !known {
			rel, _ := filepath.Rel(t.root, p)
			strays = append(strays, rel)
		}
	}
	return trees, branches, strays, elsewhere, nil
}
