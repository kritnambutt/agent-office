// Package changes is what a worker changed, for the Changes window at its desk: the files it
// touched and their diff, against the branch the office was opened on. While anyone has the window
// open, the office polls that worker's checkout (its worktree, or the project folder) every couple
// of seconds and pushes the file list whenever it changes. Diffs of single files are fetched on
// demand. A port of src/server/changes.ts.
package changes

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	pollEvery = 2 * time.Second
	maxFiles  = 400
	maxDiff   = 200_000
	// Untracked files bigger than this aren't read to count their lines.
	maxCountBytes = 8 * 1024 * 1024
	// Pictures bigger than this aren't previewed.
	maxImageBytes = 10 * 1024 * 1024
	longTimeout   = 120 * time.Second
)

// Target is a worker's checkout.
type Target struct {
	// The worker's name, for toasts.
	Name string
	// Absolute directory it works in.
	Cwd string
	// That directory relative to the office dir ("" for the project itself).
	Rel string
	// The commit its worktree branched from, when it has one.
	WorktreeBase string
}

// Events are how the Changes window hears from the office.
type Events struct {
	// State goes to the watchers listed.
	State func(state protocol.ChangesState, clients []string)
	Toast func(text, level string)
	// Something changed on GitHub (a pull request was opened): refresh the boards.
	RefreshGitHub func()
}

// PR is a pull request of a branch.
type PR = protocol.ChangesStatePr

type watch struct {
	workerID string
	clients  map[string]bool
	stop     chan struct{}
	// One poll at a time: the timer's skip a poll under way, an action's wait for it.
	polling sync.Mutex
	last    *protocol.ChangesState
	// The last state without its timestamp, to send only real changes.
	lastKey string
	busy    string
}

// Changes follows the workers' checkouts of one floor.
type Changes struct {
	dir string
	// The branch the office was opened on: what diffs are taken against and what pull requests target.
	baseBranch string
	target     func(workerID string) *Target
	// An open pull request whose head is that branch, from the PR board.
	openPull func(branch string) *PR
	events   Events

	mu      sync.Mutex
	watches map[string]*watch
	// Pull requests opened from the office, until the GitHub boards catch up, by branch.
	opened map[string]PR
}

// New follows the checkouts target finds, in a project opened on baseBranch.
func New(dir, baseBranch string, target func(workerID string) *Target, openPull func(branch string) *PR, events Events) *Changes {
	if baseBranch == "HEAD" {
		baseBranch = ""
	}
	return &Changes{dir: dir, baseBranch: baseBranch, target: target, openPull: openPull, events: events, watches: map[string]*watch{}, opened: map[string]PR{}}
}

// Watch starts sending a client what a worker changed.
func (c *Changes) Watch(workerID, clientID string) {
	c.mu.Lock()
	w := c.entry(workerID)
	// An entry an action made (see action) has no timer yet.
	if w.stop == nil {
		w.stop = make(chan struct{})
		go c.tick(w, w.stop)
	}
	w.clients[clientID] = true
	last := w.last
	c.mu.Unlock()
	if last != nil {
		c.events.State(*last, []string{clientID})
	}
	go c.poll(w, true)
}

func (c *Changes) tick(w *watch, stop chan struct{}) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			c.poll(w, false)
		}
	}
}

// Unwatch stops sending a client what a worker changed.
func (c *Changes) Unwatch(workerID, clientID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unwatch(workerID, clientID)
}

// UnwatchAll is a client gone.
func (c *Changes) UnwatchAll(clientID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.watches {
		c.unwatch(id, clientID)
	}
}

// Forget is the worker gone.
func (c *Changes) Forget(workerID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop(workerID)
}

// Stop stops every watch.
func (c *Changes) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.watches {
		c.drop(id)
	}
}

// Diff is the diff of one changed file, as `git diff` prints it, or why there isn't one.
func (c *Changes) Diff(workerID, file string) (diff string, truncated bool, errText string) {
	t := c.target(workerID)
	if t == nil {
		return "", false, "No such worker"
	}
	f, why := c.changedFile(workerID, t, file)
	if f == nil {
		return "", false, why
	}
	var out string
	if f.Status == "?" {
		// Exit code 1 just means the file isn't empty.
		r, err := run("git", []string{"diff", "--no-index", "--", "/dev/null", f.Path}, t.Cwd, defaultTimeout, nil)
		if err != nil {
			return "", false, err.Error()
		}
		if r.code > 1 {
			return "", false, reason(r, "git diff failed")
		}
		out = r.out
	} else {
		base, err := c.baseCommit(t)
		if err != nil {
			return "", false, err.Error()
		}
		args := []string{"diff", "-M", base.commit, "--"}
		if f.From != nil {
			args = append(args, *f.From)
		}
		r, err := run("git", append(args, f.Path), t.Cwd, defaultTimeout, nil)
		if err != nil {
			return "", false, err.Error()
		}
		if r.code != 0 {
			return "", false, reason(r, "git diff failed")
		}
		out = r.out
	}
	if len(out) > maxDiff {
		cut := maxDiff
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		return out[:cut], true, ""
	}
	return out, false, ""
}

// Image is one side of a changed picture, or why it can't be shown (Status and Error).
type Image struct {
	Type   string
	Body   []byte
	Status int
	Error  string
}

func refuse(status int, msg string) Image { return Image{Status: status, Error: msg} }

// File is one side of a changed picture, for the preview in the Changes window: "old" is the file
// at the commit the diff is taken from, "new" is what's in the checkout now. Only files in the
// worker's list of changes are served, and only pictures.
func (c *Changes) File(workerID, file, side string) Image {
	if ImageType(file) == "" {
		return refuse(415, "Only pictures can be previewed")
	}
	t := c.target(workerID)
	if t == nil {
		return refuse(404, "No such worker")
	}
	f, why := c.changedFile(workerID, t, file)
	if f == nil {
		return refuse(404, why)
	}
	// A renamed file was something else before; its old side is only a picture if that name was one.
	name := f.Path
	if side == "old" && f.From != nil {
		name = *f.From
	}
	typ := ImageType(name)
	if typ == "" {
		return refuse(415, "Only pictures can be previewed")
	}
	tooBig := fmt.Sprintf("That picture is over %d MB", maxImageBytes/1024/1024)
	if side == "new" {
		if f.Status == "D" {
			return refuse(404, "That file was deleted")
		}
		abs := InsideCheckout(t.Cwd, name)
		if abs == "" {
			return refuse(404, "That file is not in the checkout")
		}
		s, err := os.Stat(abs)
		if err != nil {
			return refuse(404, "That file is gone")
		}
		if !s.Mode().IsRegular() {
			return refuse(404, "That is not a file")
		}
		if s.Size() > maxImageBytes {
			return refuse(413, tooBig)
		}
		body, err := os.ReadFile(abs)
		if err != nil {
			return refuse(404, "That file is gone")
		}
		return Image{Type: typ, Body: body}
	}
	if f.Status == "?" || f.Status == "A" {
		return refuse(404, "That file is new")
	}
	base, err := c.baseCommit(t)
	if err != nil {
		return refuse(500, err.Error())
	}
	// cat-file, not show: show would run the file through any textconv filter the repo sets.
	object := base.commit + ":" + name
	size, err := git(t.Cwd, "cat-file", "-s", object)
	if err != nil {
		return refuse(500, err.Error())
	}
	if n, _ := strconv.Atoi(size); n > maxImageBytes {
		return refuse(413, tooBig)
	}
	r, err := run("git", []string{"cat-file", "blob", object}, t.Cwd, defaultTimeout, nil)
	if err != nil {
		return refuse(500, err.Error())
	}
	if r.code != 0 {
		return refuse(500, reason(r, "git cat-file failed"))
	}
	return Image{Type: typ, Body: []byte(r.out)}
}

// Commit stages everything in the checkout and commits it; with env, as whoever pressed the button
// (their git name and email). It answers why it couldn't, or "".
func (c *Changes) Commit(workerID, message, who string, env []string) string {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return "The commit needs a message"
	}
	return c.action(workerID, "Committing…", func(t *Target, _ *protocol.ChangesState) (string, error) {
		if _, err := git(t.Cwd, "add", "-A"); err != nil {
			return "", err
		}
		if _, err := gitT([]string{"commit", "-q", "-m", msg}, t.Cwd, longTimeout, env); err != nil {
			return "", err
		}
		subject, _, _ := strings.Cut(msg, "\n")
		if utf16Len(subject) > 60 {
			subject = cut16(subject, 59) + "…"
		}
		c.events.Toast(fmt.Sprintf("%s committed “%s” at %s's desk", who, subject, t.Name), "info")
		return "", nil
	})
}

// Discard throws away uncommitted changes: one file's (file non-nil), or every one in the checkout.
func (c *Changes) Discard(workerID string, file *string, who string) string {
	return c.action(workerID, "Discarding…", func(t *Target, last *protocol.ChangesState) (string, error) {
		if file != nil {
			var f *protocol.ChangedFile
			if last != nil {
				for i := range last.Files {
					if last.Files[i].Path == *file {
						f = &last.Files[i]
						break
					}
				}
			}
			if f == nil || !f.Uncommitted {
				return "That file has no uncommitted changes", nil
			}
			var err error
			if f.Status == "?" {
				_, err = git(t.Cwd, "clean", "-f", "--", f.Path)
			} else {
				args := []string{"restore", "--source=HEAD", "--staged", "--worktree", "--"}
				if f.From != nil {
					args = append(args, *f.From)
				}
				_, err = git(t.Cwd, append(args, f.Path)...)
			}
			if err != nil {
				return "", err
			}
			c.events.Toast(fmt.Sprintf("%s discarded the changes to %s at %s's desk", who, filepath.Base(f.Path), t.Name), "info")
			return "", nil
		}
		n := 0
		if last != nil {
			for _, f := range last.Files {
				if f.Uncommitted {
					n++
				}
			}
		}
		if _, err := git(t.Cwd, "reset", "-q", "--hard"); err != nil {
			return "", err
		}
		if _, err := git(t.Cwd, "clean", "-fd"); err != nil {
			return "", err
		}
		what := "the uncommitted changes"
		if n == 1 {
			what = "1 uncommitted change"
		} else if n > 1 {
			what = fmt.Sprintf("%d uncommitted changes", n)
		}
		c.events.Toast(fmt.Sprintf("%s discarded %s at %s's desk", who, what, t.Name), "info")
		return "", nil
	})
}

var prNumber = regexp.MustCompile(`/(\d+)$`)

// PullRequest pushes the branch and opens a pull request for it with gh; with env, as whoever
// pressed the button.
func (c *Changes) PullRequest(workerID, title, body, who string, env []string) string {
	if strings.TrimSpace(title) == "" {
		return "The pull request needs a title"
	}
	return c.action(workerID, "Pushing the branch and opening a pull request…", func(t *Target, last *protocol.ChangesState) (string, error) {
		s := last
		if s == nil {
			st := c.compute(workerID, t)
			s = &st
		}
		branch, prBase := deref(s.Branch), deref(s.PrBase)
		if branch == "" || prBase == "" {
			return "This checkout isn't on a branch of its own", nil
		}
		if s.Pr != nil {
			return fmt.Sprintf("There's already a pull request for %s: %s", branch, s.Pr.Url), nil
		}
		for _, f := range s.Files {
			if f.Uncommitted {
				return "Commit the changes first", nil
			}
		}
		if s.Ahead == 0 {
			return fmt.Sprintf("%s has no commits that %s lacks", branch, prBase), nil
		}
		out, err := git(t.Cwd, "remote")
		if err != nil {
			return "", err
		}
		var remotes []string
		for _, r := range strings.Split(out, "\n") {
			if r != "" {
				remotes = append(remotes, r)
			}
		}
		remote := ""
		for _, r := range remotes {
			if r == "origin" {
				remote = r
			}
		}
		if remote == "" && len(remotes) > 0 {
			remote = remotes[0]
		}
		if remote == "" {
			return "This project has no git remote to push to", nil
		}
		if _, err := gitT([]string{"push", "-u", remote, branch}, t.Cwd, longTimeout, env); err != nil {
			return "", err
		}
		r, err := run("gh", []string{"pr", "create", "--head", branch, "--base", prBase, "--title", strings.TrimSpace(title), "--body", body}, t.Cwd, longTimeout, env)
		if err != nil {
			return "", err
		}
		lines := strings.Split(strings.TrimSpace(r.out), "\n")
		url := lines[len(lines)-1]
		if r.code != 0 || !(strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")) {
			fallback := url
			if fallback == "" {
				fallback = "gh pr create failed"
			}
			return "", &gitError{reason(r, fallback)}
		}
		number := 0
		if m := prNumber.FindStringSubmatch(url); m != nil {
			number, _ = strconv.Atoi(m[1])
		}
		c.mu.Lock()
		c.opened[branch] = PR{Number: float64(number), Url: url}
		c.mu.Unlock()
		c.events.Toast(fmt.Sprintf("%s opened a pull request for %s: %s", who, t.Name, url), "info")
		c.events.RefreshGitHub()
		return "", nil
	})
}

// ---------------------------------------------------------------------------

// drop ends a watch; c.mu is held.
func (c *Changes) drop(workerID string) {
	w := c.watches[workerID]
	if w == nil {
		return
	}
	if w.stop != nil {
		close(w.stop)
		w.stop = nil
	}
	delete(c.watches, workerID)
}

// unwatch takes a client off a watch; c.mu is held.
func (c *Changes) unwatch(workerID, clientID string) {
	w := c.watches[workerID]
	if w == nil {
		return
	}
	delete(w.clients, clientID)
	// Keep the entry while an action runs, so its outcome still reaches whoever asked for it.
	if len(w.clients) == 0 && w.busy == "" {
		c.drop(workerID)
	}
}

// entry is the watch on a worker's checkout, made when there is none yet; c.mu is held.
func (c *Changes) entry(workerID string) *watch {
	w := c.watches[workerID]
	if w == nil {
		w = &watch{workerID: workerID, clients: map[string]bool{}}
		c.watches[workerID] = w
	}
	return w
}

// changedFile is a file in the worker's list of changes, looking again when it isn't in the last one.
func (c *Changes) changedFile(workerID string, t *Target, file string) (*protocol.ChangedFile, string) {
	c.mu.Lock()
	var state *protocol.ChangesState
	if w := c.watches[workerID]; w != nil {
		state = w.last
	}
	c.mu.Unlock()
	if state == nil || find(state.Files, file) == nil {
		s := c.compute(workerID, t)
		state = &s
	}
	if f := find(state.Files, file); f != nil {
		return f, ""
	}
	if state.Error != nil {
		return nil, *state.Error
	}
	return nil, "That file has no changes"
}

func find(files []protocol.ChangedFile, p string) *protocol.ChangedFile {
	for i := range files {
		if files[i].Path == p {
			f := files[i]
			return &f
		}
	}
	return nil
}

// action runs one commit, discard or pull request at a time per checkout, showing watchers that
// it's in progress. fn answers a refusal, or fails.
func (c *Changes) action(workerID, label string, fn func(t *Target, last *protocol.ChangesState) (string, error)) string {
	t := c.target(workerID)
	if t == nil {
		return "No such worker"
	}
	c.mu.Lock()
	w := c.entry(workerID)
	if w.busy != "" {
		busy := strings.TrimSuffix(strings.ToLower(w.busy), "…")
		c.mu.Unlock()
		return "Hold on — still " + busy
	}
	w.busy = label
	last := w.last
	var show *protocol.ChangesState
	if last != nil {
		s := *last
		s.Busy = &label
		show = &s
	}
	c.mu.Unlock()
	if show != nil {
		c.push(w, *show)
	}
	refusal, err := fn(t, last)
	if err != nil {
		var g *gitError
		if errors.As(err, &g) {
			refusal = g.msg
		} else {
			refusal = err.Error()
		}
	}
	c.mu.Lock()
	w.busy = ""
	w.lastKey = "" // the next poll always reaches the watchers, to clear the busy state
	c.mu.Unlock()
	c.poll(w, true)
	c.mu.Lock()
	if len(w.clients) == 0 && c.watches[workerID] == w {
		c.drop(workerID)
	}
	c.mu.Unlock()
	return refusal
}

// poll looks at the checkout again and tells the watchers when it changed. A poll of the timer's
// is skipped while another runs, or when nobody watches; now waits for one under way.
func (c *Changes) poll(w *watch, now bool) {
	if now {
		w.polling.Lock()
	} else if !w.polling.TryLock() {
		return
	}
	defer w.polling.Unlock()
	c.mu.Lock()
	gone := c.watches[w.workerID] != w
	idle := len(w.clients) == 0
	c.mu.Unlock()
	if gone || (!now && idle) {
		return
	}
	var state protocol.ChangesState
	if t := c.target(w.workerID); t != nil {
		state = c.compute(w.workerID, t)
	} else {
		state = errorState(w.workerID, "", "No such worker")
	}
	c.mu.Lock()
	if w.busy != "" {
		busy := w.busy
		state.Busy = &busy
	}
	keyed := state
	keyed.At = 0
	b, _ := json.Marshal(keyed)
	changed := string(b) != w.lastKey
	if changed {
		w.lastKey = string(b)
	}
	w.last = &state
	c.mu.Unlock()
	if changed {
		c.push(w, state)
	}
}

func (c *Changes) push(w *watch, state protocol.ChangesState) {
	c.mu.Lock()
	w.last = &state
	clients := make([]string, 0, len(w.clients))
	for id := range w.clients {
		clients = append(clients, id)
	}
	c.mu.Unlock()
	if len(clients) > 0 {
		sort.Strings(clients)
		c.events.State(state, clients)
	}
}

type base struct {
	commit, label, branch, prBase string
}

// baseCommit is the commit the diff is taken from, and what to call it.
func (c *Changes) baseCommit(t *Target) (base, error) {
	head, err := git(t.Cwd, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return base{}, gitErr("No commits yet")
	}
	branch := gitMaybe(t.Cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if branch == "" {
		branch = "HEAD"
	}
	onBranch := branch != "HEAD"
	var refs []string
	label := "HEAD"
	if c.baseBranch != "" && branch != c.baseBranch && gitMaybe(t.Cwd, "rev-parse", "--verify", "--quiet", "refs/heads/"+c.baseBranch) != "" {
		// Origin's copy too, whichever is newer: a worktree starts from pull requests merged there that
		// the project may never have pulled, and they aren't this worker's changes.
		remote := "refs/remotes/origin/" + c.baseBranch
		refs = []string{c.baseBranch}
		if gitMaybe(t.Cwd, "rev-parse", "--verify", "--quiet", remote) != "" {
			refs = append(refs, remote)
		}
		label = c.baseBranch
	} else if t.WorktreeBase != "" && branch != c.baseBranch {
		refs = []string{t.WorktreeBase}
		label = t.WorktreeBase[:min(7, len(t.WorktreeBase))]
	} else if up := gitMaybe(t.Cwd, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); up != "" {
		// On the base branch itself: what isn't pushed yet, when it tracks a remote.
		refs = []string{up}
		label = up
	}
	// With two refs, git takes the merge base with a merge of them both: the newer one's, as a rule.
	commit := head
	if len(refs) > 0 {
		if mb := gitMaybe(t.Cwd, append([]string{"merge-base", "HEAD"}, refs...)...); mb != "" {
			commit = mb
		}
	}
	b := base{commit: commit, label: label}
	if onBranch {
		b.branch = branch
		if c.baseBranch != "" && branch != c.baseBranch {
			b.prBase = c.baseBranch
		}
	}
	return b, nil
}

func (c *Changes) compute(workerID string, t *Target) protocol.ChangesState {
	s, err := c.list(workerID, t)
	if err != nil {
		return errorState(workerID, t.Rel, err.Error())
	}
	return s
}

func (c *Changes) list(workerID string, t *Target) (protocol.ChangesState, error) {
	b, err := c.baseCommit(t)
	if err != nil {
		return protocol.ChangesState{}, err
	}
	numstat, err := git(t.Cwd, "diff", "--numstat", "-M", "-z", b.commit)
	if err != nil {
		return protocol.ChangesState{}, err
	}
	names, err := git(t.Cwd, "diff", "--name-status", "-M", "-z", b.commit)
	if err != nil {
		return protocol.ChangesState{}, err
	}
	status, err := git(t.Cwd, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return protocol.ChangesState{}, err
	}
	files := map[string]*protocol.ChangedFile{}
	// --name-status -z: "M\0path\0", renames "R100\0old\0new\0".
	ns := fields(names)
	for i := 0; i < len(ns); {
		kind := ns[i][:min(1, len(ns[i]))]
		i++
		renamed := kind == "R" || kind == "C"
		var from *string
		if renamed {
			if i >= len(ns) {
				break
			}
			f := ns[i]
			from = &f
			i++
		}
		if i >= len(ns) {
			break
		}
		p := ns[i]
		i++
		st := protocol.ChangeStatus("M")
		switch {
		case renamed:
			st = "R"
		case kind == "A" || kind == "D" || kind == "T":
			st = protocol.ChangeStatus(kind)
		}
		files[p] = &protocol.ChangedFile{Path: p, From: from, Status: st}
	}
	// --numstat -z: "add\tdel\tpath\0", renames "add\tdel\t\0old\0new\0"; binaries count as "-".
	nst := fields(numstat)
	for i := 0; i < len(nst); {
		parts := strings.SplitN(nst[i], "\t", 3)
		i++
		for len(parts) < 3 {
			parts = append(parts, "")
		}
		a, d, p := parts[0], parts[1], parts[2]
		if p == "" {
			i += 2
			if i-1 >= len(nst) {
				continue
			}
			p = nst[i-1]
		}
		f := files[p]
		if f == nil {
			continue
		}
		if a == "-" {
			f.Binary = true
		} else {
			f.Additions, f.Deletions = jsNumber(a), jsNumber(d)
		}
	}
	// status --porcelain -z: "XY path\0", renames "XY new\0old\0", untracked "?? path\0".
	var untracked []string
	sf := fields(status)
	for i := 0; i < len(sf); {
		rec := sf[i]
		i++
		if len(rec) < 3 {
			continue
		}
		xy, p := rec[:2], rec[3:]
		if xy == "??" {
			untracked = append(untracked, p)
			continue
		}
		if f := files[p]; f != nil {
			f.Uncommitted = true
		}
		if strings.ContainsAny(xy, "RC") {
			if i < len(sf) {
				if g := files[sf[i]]; g != nil {
					g.Uncommitted = true
				}
			}
			i++
		}
	}
	for _, p := range untracked {
		if files[p] == nil {
			files[p] = &protocol.ChangedFile{Path: p, Status: "?", Uncommitted: true}
		}
	}
	all := make([]protocol.ChangedFile, 0, len(files))
	for _, f := range files {
		all = append(all, *f)
	}
	sort.Slice(all, func(i, j int) bool { return collate(all[i].Path, all[j].Path) < 0 })
	list := all[:min(len(all), maxFiles)]
	var wg sync.WaitGroup
	for i := range list {
		wg.Add(1)
		go func(f *protocol.ChangedFile) {
			defer wg.Done()
			abs := filepath.Join(t.Cwd, f.Path)
			if f.Status == "?" {
				n, binary := countLines(abs)
				f.Additions, f.Binary = float64(n), binary
			}
			if f.Status != "D" {
				f.Sig = signature(abs)
			}
		}(&list[i])
	}
	wg.Wait()
	ahead, _ := strconv.Atoi(gitMaybe(t.Cwd, "rev-list", "--count", b.commit+"..HEAD"))
	state := protocol.ChangesState{
		WorkerId: workerID, Dir: t.Rel, Base: b.label, Ahead: float64(ahead), Files: list,
		More: float64(len(all) - len(list)), At: float64(time.Now().UnixMilli()),
	}
	branch := b.branch
	if branch == "" {
		branch = "HEAD"
	}
	state.Branch = &branch
	if ahead > 0 {
		if subject := gitMaybe(t.Cwd, "log", "-1", "--format=%s"); subject != "" {
			state.Subject = &subject
		}
	}
	if b.prBase != "" {
		prBase := b.prBase
		state.PrBase = &prBase
	}
	if b.branch != "" {
		c.mu.Lock()
		pr, ok := c.opened[b.branch]
		c.mu.Unlock()
		if ok {
			state.Pr = &pr
		} else if c.openPull != nil {
			state.Pr = c.openPull(b.branch)
		}
	}
	return state, nil
}

func errorState(workerID, dir, msg string) protocol.ChangesState {
	return protocol.ChangesState{WorkerId: workerID, Dir: dir, Base: "HEAD", Files: []protocol.ChangedFile{}, Error: &msg, At: float64(time.Now().UnixMilli())}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// jsNumber is Number(s) || 0 for git's counts.
func jsNumber(s string) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return n
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// cut16 is s.slice(0, n) in UTF-16 units, without splitting a character.
func cut16(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// collate orders paths roughly as localeCompare does (ICU's root collation): the whole string by
// base letters first (punctuation in ICU's order, then digits, then letters without regard to case
// or accents), then by accents, then lower case before upper.
func collate(a, b string) int {
	ka, kb := keys(a), keys(b)
	for level := range 3 {
		for i := 0; i < len(ka) && i < len(kb); i++ {
			if d := ka[i][level] - kb[i][level]; d != 0 {
				return d
			}
		}
		if len(ka) != len(kb) {
			return len(ka) - len(kb)
		}
	}
	return 0
}

// punctuation is ICU's order of ASCII punctuation and symbols, which all come before digits.
const punctuation = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

var accents = map[rune]rune{}

func init() {
	for base, all := range map[rune]string{'a': "àáâãäåā", 'c': "çćč", 'e': "èéêëēěę", 'i': "ìíîïī", 'n': "ñń", 'o': "òóôõöøō", 'u': "ùúûüūů", 'y': "ýÿ", 's': "śš", 'z': "źżž"} {
		for _, r := range all {
			accents[r] = base
		}
	}
}

// keys are each character's primary, secondary and tertiary weight.
func keys(s string) [][3]int {
	out := make([][3]int, 0, len(s))
	for _, r := range s {
		lower := unicode.ToLower(r)
		var k [3]int
		if base, ok := accents[lower]; ok {
			lower, k[1] = base, 1
		}
		switch {
		case unicode.IsSpace(r):
			k[0] = int(r)
		case strings.ContainsRune(punctuation, r):
			k[0] = 0x100 + strings.IndexRune(punctuation, r)
		case unicode.IsDigit(r):
			k[0] = 0x200 + int(r)
		case unicode.IsLetter(lower):
			k[0] = 0x1000 + int(lower)
		default:
			k[0] = 0x180 + int(r)%0x80
		}
		if unicode.IsUpper(r) {
			k[2] = 1
		}
		out = append(out, k)
	}
	return out
}
