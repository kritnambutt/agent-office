package workers

// Pull requests for a worker's branch: the one it opened itself, the one someone says is its own,
// and opening one from its desk with a title and body drafted from its task (src/server/workers/pr.ts).
// A worker across repositories isn't ported: it opens none here.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	prTitleMax = 72
	prTaskMax  = 2500
	// How many of the pull requests a worker opened before its latest are remembered.
	maxPastPrs = 20
)

var (
	// gh pr create being run, alone or in a longer line: not one that only names it.
	createsPr = regexp.MustCompile(`(?:^|[\s;&|(])gh\s+pr\s+create\b`)
	prURL     = regexp.MustCompile(`https://github\.com/([\w.-]+/[\w.-]+)/pull/(\d+)`)
	prNumber  = regexp.MustCompile(`/pull/(\d+)`)
	issueLine = regexp.MustCompile(`(?i)\bissue #(\d+):\s*["“](.+?)["”]\.?\s*$`)
	closesRef = regexp.MustCompile(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?)\b[^\n]{0,40}?#(\d+)`)
	endPunct  = regexp.MustCompile(`[.:;,]+$`)
	firstWord = regexp.MustCompile(`^\S+\s+`)
	remoteURL = regexp.MustCompile(`(?i)github\.com[/:]([\w.-]+)/([\w.-]+?)(?:\.git)?/*$`)
)

// OwnPr is the pull request a worker opened itself, read off a shell command it ran and what that
// printed: gh pr create prints the new pull request's URL, or the one its branch already had. The
// last one printed is it.
func OwnPr(command any, output string) (repo string, number int, url string, ok bool) {
	c, isText := command.(string)
	if !isText || !createsPr.MatchString(c) {
		return "", 0, "", false
	}
	all := prURL.FindAllStringSubmatch(output, -1)
	if len(all) == 0 {
		return "", 0, "", false
	}
	last := all[len(all)-1]
	n, _ := strconv.Atoi(last[2])
	return last[1], n, last[0], true
}

// originRepo is owner/name of the floor's project on GitHub, or "".
func (m *Manager) originRepo() string {
	m.originOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", "remote", "get-url", "origin")
		cmd.Dir = m.o.Dir
		out, err := cmd.Output()
		if err != nil {
			return
		}
		if g := remoteURL.FindStringSubmatch(strings.TrimSpace(string(out))); g != nil {
			m.origin = g[1] + "/" + g[2]
		}
	})
	return m.origin
}

// notePr: a worker ran gh pr create itself (see OwnPr), and that pull request is its own from then
// on, as one opened from its desk is. A worker in the main checkout works on a branch the office
// never made, so this is how the office knows which pull request is whose. m.mu is held; git is
// asked off it.
func (m *Manager) notePr(w *worker, command any, output string) {
	repo, n, url, ok := OwnPr(command, output)
	if !ok || len(w.info.Repos) > 0 {
		return
	}
	go func() {
		if !strings.EqualFold(m.originRepo(), repo) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		info := &w.info
		if m.workers[info.Id] != w || (info.Pr != nil && int(info.Pr.Number) == n) {
			return
		}
		// The one it had may still be open (a second task, a follow-up): it stays its own too.
		if info.Pr != nil {
			var past []float64
			for _, p := range append(slices.Clone(info.PastPrs), info.Pr.Number) {
				if p != float64(n) && !slices.Contains(past, p) {
					past = append(past, p)
				}
			}
			info.PastPrs = past[max(0, len(past)-maxPastPrs):]
		}
		info.Pr = &protocol.WorkerInfoPr{Number: float64(n), Url: url}
		m.persist()
		m.update(w)
		name := info.Name
		m.emit(func(e Events) { e.Toast(name+" opened PR #"+strconv.Itoa(n), "info") })
	}()
}

// LinkPr says which pull request is a worker's, or with nil that it has none: for one the office
// couldn't tell by itself. A message when there's no such worker.
func (m *Manager) LinkPr(id string, pr *protocol.WorkerInfoPr) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.workers[id]
	if w == nil {
		return "No such worker"
	}
	w.info.Pr = pr
	// Whoever says so knows better than what the office gathered.
	w.info.PastPrs = nil
	m.persist()
	m.update(w)
	return ""
}

// OpenedPr is a worker's pull request, opened from its desk or found open already.
type OpenedPr struct {
	Number int
	URL    string
	// The branch already had it.
	Existed bool
	// The worktree still has uncommitted changes, which aren't in it.
	Dirty bool
}

// runText runs a command, as Node's run() does: its output trimmed, or its stderr's last two lines.
func runText(name string, args []string, dir string, timeout time.Duration, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		text := strings.TrimSpace(stderr.String())
		if text == "" {
			text = strings.TrimSpace(err.Error())
		}
		var lines []string
		for _, l := range strings.Split(text, "\n") {
			if l != "" {
				lines = append(lines, l)
			}
		}
		msg := strings.Join(lines[max(0, len(lines)-2):], " ")
		if msg == "" {
			msg = name + " failed"
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// gh runs the GitHub CLI: the office's runner when it has one.
func (m *Manager) gh(args []string, dir string, timeout time.Duration, env []string) (string, error) {
	if m.o.Gh != nil {
		return m.o.Gh(args, dir, timeout, env)
	}
	return runText("gh", args, dir, timeout, env)
}

// OpenPr pushes a worktree worker's branch and opens a pull request for it, with a title and body
// drafted from its task, as env (whoever pressed the button) or else the office. The branch may
// already have an open pull request (a second press, or one opened by hand): that one is used.
func (m *Manager) OpenPr(id, by string, env []string) (OpenedPr, string) {
	m.mu.Lock()
	w := m.workers[id]
	if w == nil {
		m.mu.Unlock()
		return OpenedPr{}, "No such worker"
	}
	info := &w.info
	name := info.Name
	switch {
	case info.Worktree == nil:
		m.mu.Unlock()
		return OpenedPr{}, name + " works in the main checkout — only workers with their own worktree can open a PR"
	case info.PrOpening != nil && *info.PrOpening:
		m.mu.Unlock()
		return OpenedPr{}, name + "'s pull request is already being opened"
	case info.Status == "starting" || info.Status == "working" || info.Status == "needs_input":
		what := string(info.Status)
		if what == "needs_input" {
			what = "waiting on input"
		}
		m.mu.Unlock()
		return OpenedPr{}, name + " is still " + what + " — wait until it's done"
	case len(info.Repos) > 0:
		m.mu.Unlock()
		return OpenedPr{}, "Pull requests across repositories aren't in this office yet: open them from each worktree"
	}
	wt := *info.Worktree
	cwd := filepath.Join(m.o.Dir, wt.Path)
	if _, err := os.Stat(cwd); err != nil {
		m.mu.Unlock()
		return OpenedPr{}, name + "'s worktree is gone (" + wt.Path + ")"
	}
	opening := true
	info.PrOpening = &opening
	m.update(w)
	m.mu.Unlock()

	pr, why, err := m.openPr(w, wt, cwd, by, env)
	if err != nil {
		why = "Couldn't open a PR for " + name + ": " + err.Error()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	info.PrOpening = nil
	if why == "" && m.workers[id] == w {
		info.Pr = &protocol.WorkerInfoPr{Number: float64(pr.Number), Url: pr.URL}
		m.persist()
	}
	// The worker may have been sent home meanwhile; an update would bring it back as a ghost.
	if m.workers[id] == w {
		m.update(w)
	}
	return pr, why
}

// openPr does the work of OpenPr off the lock: a pull request, why there's none, or what failed.
func (m *Manager) openPr(w *worker, wt protocol.WorkerInfoWorktree, cwd, by string, env []string) (OpenedPr, string, error) {
	// The pull request comes from the branch its work is on, which may be one it made itself.
	branch := wt.Branch
	if now, moved := m.current(wt); moved {
		m.mu.Lock()
		if m.workers[w.info.Id] == w && w.info.Worktree != nil && sameWorktree(*w.info.Worktree, wt) {
			w.info.Worktree = &now
			m.update(w)
			m.persist()
		}
		m.mu.Unlock()
		branch = now.Branch
	}
	m.mu.Lock()
	info := w.info
	m.mu.Unlock()
	environ := os.Environ()
	log, err := runText("git", []string{"log", "--reverse", "--format=%h %s", wt.Base + ".." + branch}, cwd, 30*time.Second, environ)
	if err != nil {
		return OpenedPr{}, "", err
	}
	var commits []string
	for _, l := range strings.Split(log, "\n") {
		if l != "" {
			commits = append(commits, l)
		}
	}
	status, err := runText("git", []string{"status", "--porcelain"}, cwd, 30*time.Second, environ)
	if err != nil {
		return OpenedPr{}, "", err
	}
	dirty := status != ""
	if len(commits) == 0 {
		if dirty {
			return OpenedPr{}, info.Name + " hasn't committed anything yet — ask it to commit first", nil
		}
		return OpenedPr{}, info.Name + " has no commits on " + branch + " yet", nil
	}
	out, err := m.gh([]string{"pr", "list", "--head", branch, "--state", "open", "--limit", "1", "--json", "number,url"}, cwd, 30*time.Second, nil)
	if err != nil {
		return OpenedPr{}, "", err
	}
	var found []struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}
	if out = strings.TrimSpace(out); out != "" {
		if err := json.Unmarshal([]byte(out), &found); err != nil {
			return OpenedPr{}, "", err
		}
	}
	if len(found) > 0 {
		return OpenedPr{Number: found[0].Number, URL: found[0].URL, Existed: true, Dirty: dirty}, "", nil
	}
	pushEnv := environ
	if env != nil {
		pushEnv = env
	}
	if _, err := runText("git", []string{"push", "-u", "origin", branch}, cwd, 90*time.Second, pushEnv); err != nil {
		return OpenedPr{}, "", err
	}
	base := ""
	for _, c := range []string{deref(wt.From), m.trees.CurrentBranch()} {
		if c == "" || c == branch {
			continue
		}
		if _, err := runText("git", []string{"rev-parse", "--verify", "--quiet", "refs/remotes/origin/" + c}, m.o.Dir, 30*time.Second, environ); err == nil {
			base = c
			break
		}
	}
	title, body := draftPr(info, commits, by)
	args := []string{"pr", "create", "--head", branch}
	if base != "" {
		args = append(args, "--base", base)
	}
	out, err = m.gh(append(args, "--title", title, "--body", body), cwd, 60*time.Second, env)
	if err != nil {
		return OpenedPr{}, "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	url := lines[len(lines)-1]
	n := 0
	if g := prNumber.FindStringSubmatch(url); g != nil {
		n, _ = strconv.Atoi(g[1])
	}
	if n == 0 {
		return OpenedPr{}, "", errors.New("gh did not return a pull request URL (" + truncate(out, 120) + ")")
	}
	return OpenedPr{Number: n, URL: url, Dirty: dirty}, "", nil
}

// draftPr is a pull request title and body from what the worker was asked to do. The title is the
// issue's title when the task came off the issues board, else the task's first line; the body
// carries the task, the commits, a "Closes #n" when the task asked for one, and which desk it came from.
func draftPr(info protocol.WorkerInfo, commits []string, by string) (title, body string) {
	task := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(deref(info.Prompt)))
	first := ""
	for _, l := range strings.Split(task, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			first = l
			break
		}
	}
	// The issues board hands work over as: Work on GitHub issue #12: "Title".
	issue := issueLine.FindStringSubmatch(first)
	title = ""
	switch {
	case issue != nil && issue[2] != "":
		title = issue[2]
	case endPunct.ReplaceAllString(first, "") != "":
		title = endPunct.ReplaceAllString(first, "")
	case len(commits) > 0 && firstWord.ReplaceAllString(commits[0], "") != "":
		title = firstWord.ReplaceAllString(commits[0], "")
	case info.Worktree != nil && info.Worktree.Branch != "":
		title = info.Worktree.Branch
	default:
		title = info.Name
	}
	title = truncate(title, prTitleMax)
	closes := ""
	if g := closesRef.FindStringSubmatch(task); g != nil {
		closes = g[1]
	} else if issue != nil {
		closes = issue[1]
	}
	var parts []string
	if task != "" {
		t := task
		if units(t) > prTaskMax {
			t = cutUnits(t, prTaskMax) + "…"
		}
		parts = append(parts, "## Task\n\n"+t)
	}
	list := make([]string, len(commits))
	for i, c := range commits {
		sha, subject, _ := strings.Cut(c, " ")
		list[i] = "- `" + sha + "` " + subject
	}
	parts = append(parts, "## Commits\n\n"+strings.Join(list, "\n"))
	if closes != "" {
		parts = append(parts, "Closes #"+closes)
	}
	desk := info.DeskId
	if seat, ok := SeatByID(info.DeskId); ok && seat.Label != "" {
		desk = seat.Label
	}
	parts = append(parts, "_Opened from Agent Office by "+by+" · "+info.Name+" at "+desk+"_")
	return title, strings.Join(parts, "\n\n")
}

// SyncBranches looks at every worker's worktree branch again: for when new pull requests may have come in.
func (m *Manager) SyncBranches() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.workers {
		m.syncBranch(w)
	}
}
