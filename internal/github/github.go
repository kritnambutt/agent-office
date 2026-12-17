package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/serial"
)

const (
	refreshEvery = 90 * time.Second
	// How long the repo's list of labels is kept before the label picker asks GitHub again.
	labelsFor = time.Minute
)

var pullListFields = []string{"number", "title", "state", "isDraft", "url", "author", "labels", "reviewDecision", "headRefName", "headRefOid", "baseRefName", "createdAt", "updatedAt", "additions", "deletions", "statusCheckRollup", "mergeable", "body", "closingIssuesReferences"}

var requiredPullFields = []string{"number", "title", "state"}

var unsupported = regexp.MustCompile(`(?i)^Unknown JSON field: "([^"]+)"`)

// Issues and Pulls are what the boards show.
type (
	Issues = protocol.GhIssuesMsgState
	Pulls  = protocol.GhPullsMsgState
)

// RepoInfo is the repository's full name and how it lets PRs merge.
type RepoInfo struct {
	NameWithOwner string   `json:"nameWithOwner"`
	Methods       []string `json:"methods"`
}

// ReviewComment is a comment on a line of a PR's diff.
type ReviewComment struct {
	ID        float64  `json:"id"`
	ReplyTo   *float64 `json:"replyTo,omitzero"`
	Author    string   `json:"author"`
	Body      string   `json:"body"`
	CreatedAt any      `json:"createdAt"`
	URL       any      `json:"url"`
	Path      any      `json:"path"`
	Line      *float64 `json:"line"`
	Side      string   `json:"side"`
}

// PullDetail is what a PR's window shows beyond its card.
type PullDetail struct {
	Number           float64              `json:"number"`
	Body             string               `json:"body"`
	State            any                  `json:"state"`
	IsDraft          bool                 `json:"isDraft"`
	ReviewDecision   string               `json:"reviewDecision"`
	HeadRefName      any                  `json:"headRefName"`
	BaseRefName      any                  `json:"baseRefName"`
	Mergeable        string               `json:"mergeable"`
	MergeStateStatus string               `json:"mergeStateStatus"`
	Commits          int                  `json:"commits"`
	Comments         []protocol.GhComment `json:"comments"`
	Reviews          []protocol.GhComment `json:"reviews"`
	ReviewComments   []ReviewComment      `json:"reviewComments"`
	Checks           []Check              `json:"checks"`
	Repo             RepoInfo             `json:"repo"`
	Viewer           string               `json:"viewer"`
}

// IssueDetail is what an issue's window shows beyond its card.
type IssueDetail struct {
	Number   float64              `json:"number"`
	State    any                  `json:"state"`
	Body     string               `json:"body"`
	Comments []protocol.GhComment `json:"comments"`
	Viewer   string               `json:"viewer"`
}

// Label is one of the repository's labels, for the label picker.
type Label struct {
	Name        string  `json:"name"`
	Color       string  `json:"color"`
	Description *string `json:"description,omitzero"`
}

// GitHub is one floor's boards.
type GitHub struct {
	dir      string
	run      Runner
	onIssues func(Issues)
	onPulls  func(Pulls)
	now      func() time.Time
	events   *serial.Queue

	mu        sync.Mutex
	issues    Issues
	pulls     Pulls
	repo      *RepoInfo
	viewer    *string
	labelList *labelCache
	relabeled map[string]relabel
	claims    *Claims
	listing   chan struct{}
	stop      chan struct{}
	stopOnce  sync.Once
}

type labelCache struct {
	at   time.Time
	list []Label
}

type relabel struct {
	labels []protocol.GhLabel
	at     int64
}

// New makes a floor's boards for the checkout in dir. onIssues and onPulls get every change, in
// order, on a goroutine of their own. run is Gh unless a test fakes it.
func New(dir string, run Runner, onIssues func(Issues), onPulls func(Pulls)) *GitHub {
	if run == nil {
		run = Gh
	}
	return &GitHub{
		dir: dir, run: run, onIssues: onIssues, onPulls: onPulls, now: time.Now, events: serial.New(),
		issues: Issues{Items: []protocol.GhIssue{}}, pulls: Pulls{Items: []protocol.GhPull{}},
		relabeled: map[string]relabel{}, claims: NewClaims(), stop: make(chan struct{}),
	}
}

// Start looks at GitHub now and every 90 seconds after.
func (g *GitHub) Start() {
	go g.Refresh()
	go func() {
		t := time.NewTicker(refreshEvery)
		defer t.Stop()
		for {
			select {
			case <-g.stop:
				return
			case <-t.C:
				g.Refresh()
			}
		}
	}()
}

// Stop stops looking, and sends what's queued.
func (g *GitHub) Stop() {
	g.stopOnce.Do(func() {
		close(g.stop)
		g.events.Close()
	})
}

// Issues and Pulls are the boards as they are now.
func (g *GitHub) Issues() Issues {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.issues
}

func (g *GitHub) Pulls() Pulls {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pulls
}

func (g *GitHub) ms() int64 { return g.now().UnixMilli() }

// sendIssues and sendPulls queue the board as it is now; call them with g.mu held.
func (g *GitHub) sendIssues() {
	s := g.issues
	if g.onIssues != nil {
		g.events.Push(func() { g.onIssues(s) })
	}
}

func (g *GitHub) sendPulls() {
	s := g.pulls
	if g.onPulls != nil {
		g.events.Push(func() { g.onPulls(s) })
	}
}

// Refresh looks at both boards, and returns once it has.
func (g *GitHub) Refresh() {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); g.refreshIssues() }()
	go func() { defer wg.Done(); g.refreshPulls() }()
	wg.Wait()
}

// RepoInfo is the repository's full name and how it lets PRs merge. Asked once (again after a failure).
func (g *GitHub) RepoInfo() (RepoInfo, error) {
	g.mu.Lock()
	if g.repo != nil {
		r := *g.repo
		g.mu.Unlock()
		return r, nil
	}
	g.mu.Unlock()
	out, err := g.run([]string{"repo", "view", "--json", "nameWithOwner,squashMergeAllowed,mergeCommitAllowed,rebaseMergeAllowed"}, g.dir, 0, nil)
	if err != nil {
		return RepoInfo{}, err
	}
	var r obj
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return RepoInfo{}, err
	}
	info := RepoInfo{NameWithOwner: str(r["nameWithOwner"], "undefined"), Methods: []string{}}
	for _, m := range [][2]string{{"squash", "squashMergeAllowed"}, {"merge", "mergeCommitAllowed"}, {"rebase", "rebaseMergeAllowed"}} {
		if truthy(r[m[1]]) {
			info.Methods = append(info.Methods, m[0])
		}
	}
	if len(info.Methods) == 0 {
		info.Methods = []string{"squash", "merge", "rebase"}
	}
	g.mu.Lock()
	g.repo = &info
	g.mu.Unlock()
	return info, nil
}

// Viewer is who the office's own gh is signed in as: who it comments as for everyone without their
// own. Asked once; "" when gh can't say.
func (g *GitHub) Viewer() string {
	g.mu.Lock()
	if g.viewer != nil {
		v := *g.viewer
		g.mu.Unlock()
		return v
	}
	g.mu.Unlock()
	out, err := g.run([]string{"api", "user", "--jq", ".login"}, g.dir, 0, nil)
	if err != nil {
		return ""
	}
	v := trimSpace(out)
	g.mu.Lock()
	g.viewer = &v
	g.mu.Unlock()
	return v
}

// PullDetail is a PR's description, conversation, line comments, checks and whether it can merge.
// me is the GitHub login of whoever asked, when they're signed in to their own; "" is the office's.
func (g *GitHub) PullDetail(n int, me string) (PullDetail, error) {
	const fields = "number,body,state,isDraft,reviewDecision,headRefName,baseRefName,mergeable,mergeStateStatus,commits,comments,reviews,statusCheckRollup"
	const jq = ".[] | {id, in_reply_to_id, path, line, side, body, user: .user.login, created_at, html_url}"
	var (
		view, lineOut string
		repo          RepoInfo
		viewer        = me
		errs          [3]error
		wg            sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		view, errs[0] = g.run([]string{"pr", "view", strconv.Itoa(n), "--json", fields}, g.dir, 0, nil)
	}()
	go func() {
		defer wg.Done()
		lineOut, errs[1] = g.run([]string{"api", fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments?per_page=100", n), "--paginate", "--jq", jq}, g.dir, 0, nil)
	}()
	go func() { defer wg.Done(); repo, errs[2] = g.RepoInfo() }()
	if me == "" {
		viewer = g.Viewer()
	}
	wg.Wait()
	if err := errors.Join(errs[:]...); err != nil {
		return PullDetail{}, firstErr(errs[:])
	}
	var p obj
	if err := json.Unmarshal([]byte(view), &p); err != nil {
		return PullDetail{}, err
	}
	rows, err := lines(lineOut)
	if err != nil {
		return PullDetail{}, err
	}
	rc := []ReviewComment{}
	for _, c := range rows {
		r := ReviewComment{ID: num(c["id"]), Author: str(c["user"], "ghost"), Body: str(c["body"], ""), CreatedAt: c["created_at"], URL: c["html_url"], Path: c["path"], Side: "RIGHT"}
		if v, ok := c["in_reply_to_id"].(float64); ok {
			r.ReplyTo = &v
		}
		if v, ok := c["line"].(float64); ok {
			r.Line = &v
		}
		if c["side"] == "LEFT" {
			r.Side = "LEFT"
		}
		rc = append(rc, r)
	}
	reviews := []protocol.GhComment{}
	for _, r := range commentsOf(p["reviews"]) {
		if trimSpace(r.Body) != "" || r.State == nil || *r.State != "COMMENTED" {
			reviews = append(reviews, r)
		}
	}
	checks := []Check{}
	for _, c := range asList(p["statusCheckRollup"]) {
		checks = append(checks, checkOf(asObj(c)))
	}
	return PullDetail{
		Number:           num(p["number"]),
		Body:             str(p["body"], ""),
		State:            p["state"],
		IsDraft:          truthy(p["isDraft"]),
		ReviewDecision:   strOr(p["reviewDecision"], ""),
		HeadRefName:      p["headRefName"],
		BaseRefName:      p["baseRefName"],
		Mergeable:        strOr(p["mergeable"], "UNKNOWN"),
		MergeStateStatus: strOr(p["mergeStateStatus"], "UNKNOWN"),
		Commits:          len(asList(p["commits"])),
		Comments:         commentsOf(p["comments"]),
		Reviews:          reviews,
		ReviewComments:   rc,
		Checks:           checks,
		Repo:             repo,
		Viewer:           viewer,
	}, nil
}

func firstErr(errs []error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// PullDiff is the PR's unified diff, as git diff prints it.
func (g *GitHub) PullDiff(n int) (string, error) {
	return g.run([]string{"pr", "diff", strconv.Itoa(n), "--color", "never"}, g.dir, time.Minute, nil)
}

// IssueDetail is an issue's description and conversation.
func (g *GitHub) IssueDetail(n int, me string) (IssueDetail, error) {
	view, err := g.run([]string{"issue", "view", strconv.Itoa(n), "--json", "number,state,body,comments"}, g.dir, 0, nil)
	if err != nil {
		return IssueDetail{}, err
	}
	if me == "" {
		me = g.Viewer()
	}
	var i obj
	if err := json.Unmarshal([]byte(view), &i); err != nil {
		return IssueDetail{}, err
	}
	return IssueDetail{Number: num(i["number"]), State: i["state"], Body: str(i["body"], ""), Comments: commentsOf(i["comments"]), Viewer: me}, nil
}

// Comment comments on an issue, or on a PR's conversation (to GitHub a PR is an issue too), as `as`
// or else the office. It returns the comment as GitHub saved it, or why it couldn't.
func (g *GitHub) Comment(kind string, n int, body string, as *As) (*protocol.GhComment, string) {
	// -f sends the body as a plain string: no @file reading, no {owner} filling in.
	const jq = "{id: .node_id, author: {login: .user.login}, body, createdAt: .created_at, url: .html_url}"
	out, err := g.run([]string{"api", "--method", "POST", fmt.Sprintf("repos/{owner}/{repo}/issues/%d/comments", n), "-f", "body=" + body, "--jq", jq}, g.dir, 0, as.env())
	if err != nil {
		return nil, err.Error()
	}
	var c any
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		return nil, err.Error()
	}
	cs := commentsOf([]any{c})
	// The issue board counts comments; a PR's card shows when it was last updated.
	g.later(kind)
	return &cs[0], ""
}

// later looks at a board again, without waiting for it.
func (g *GitHub) later(kind string) {
	if kind == "issue" {
		go g.refreshIssues()
	} else {
		go g.refreshPulls()
	}
}

// Merge merges a PR, or with auto has GitHub merge it once its requirements pass. It returns why it
// couldn't, or "".
func (g *GitHub) Merge(n int, method string, deleteBranch, auto bool, as *As) string {
	repo, err := g.RepoInfo()
	if err != nil {
		return err.Error()
	}
	// --repo keeps gh out of the office's own checkout: without it, --delete-branch also deletes the
	// local branch and switches the project folder over to the base branch.
	args := []string{"pr", "merge", strconv.Itoa(n), "--" + method, "--repo", repo.NameWithOwner}
	if deleteBranch {
		args = append(args, "--delete-branch")
	}
	if auto {
		args = append(args, "--auto")
	}
	if _, err := g.run(args, g.dir, 90*time.Second, as.env()); err != nil {
		return err.Error()
	}
	go g.refreshPulls()
	return ""
}

// Close closes an issue, or a pull request without merging it, optionally saying why. It returns
// why it couldn't, or "".
func (g *GitHub) Close(kind string, n int, comment, reason string, deleteBranch bool, as *As) string {
	repo, err := g.RepoInfo()
	if err != nil {
		return err.Error()
	}
	cmd := "pr"
	if kind == "issue" {
		cmd = "issue"
	}
	args := []string{cmd, "close", strconv.Itoa(n), "--repo", repo.NameWithOwner}
	// --flag=value, so a comment starting with "-" isn't read as a flag.
	if comment != "" {
		args = append(args, "--comment="+comment)
	}
	if kind == "issue" && reason != "" {
		args = append(args, "--reason="+reason)
	}
	if kind == "pull" && deleteBranch {
		args = append(args, "--delete-branch")
	}
	if _, err := g.run(args, g.dir, 0, as.env()); err != nil {
		return err.Error()
	}
	// A look already under way was asked before it closed and can still list it as open, so look again shortly after.
	go func() {
		g.refresh(kind)
		if g.stillOpen(kind, n) {
			time.Sleep(3 * time.Second)
			g.refresh(kind)
		}
	}()
	return ""
}

func (g *GitHub) refresh(kind string) {
	if kind == "issue" {
		g.refreshIssues()
	} else {
		g.refreshPulls()
	}
}

func (g *GitHub) stillOpen(kind string, n int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if kind == "issue" {
		return slices.ContainsFunc(g.issues.Items, func(i protocol.GhIssue) bool { return int(i.Number) == n && i.State == "OPEN" })
	}
	return slices.ContainsFunc(g.pulls.Items, func(p protocol.GhPull) bool { return int(p.Number) == n && p.State == "OPEN" })
}

// RepoLabels is every label the repository has, for the label picker. Asked again after a minute
// (or a failure).
func (g *GitHub) RepoLabels() ([]Label, error) {
	g.mu.Lock()
	if c := g.labelList; c != nil && g.now().Sub(c.at) <= labelsFor {
		g.mu.Unlock()
		return c.list, nil
	}
	g.mu.Unlock()
	out, err := g.run([]string{"api", "repos/{owner}/{repo}/labels?per_page=100", "--paginate", "--jq", ".[] | {name, color, description}"}, g.dir, 0, nil)
	if err != nil {
		return nil, err
	}
	rows, err := lines(out)
	if err != nil {
		return nil, err
	}
	list := []Label{}
	for _, l := range rows {
		color := "888888"
		if c := l["color"]; c != nil {
			color = str(c, "")
		}
		lb := Label{Name: str(l["name"], "undefined"), Color: "#" + color}
		if d := l["description"]; truthy(d) {
			lb.Description = ptr(str(d, ""))
		}
		list = append(list, lb)
	}
	g.mu.Lock()
	g.labelList = &labelCache{at: g.now(), list: list}
	g.mu.Unlock()
	return list, nil
}

var labelGone = regexp.MustCompile(`(?i)label does not exist`)

// SetLabels puts labels on an issue or PR and takes others off, as `as` or else the office. It
// returns the labels it has now, or why they didn't change.
func (g *GitHub) SetLabels(kind string, n int, add, remove []string, as *As) ([]protocol.GhLabel, string) {
	path := fmt.Sprintf("repos/{owner}/{repo}/issues/%d/labels", n)
	const jq = "[.[] | {name, color}]"
	parse := func(out string) []protocol.GhLabel {
		var raw any
		_ = json.Unmarshal([]byte(out), &raw)
		return labelsOf(raw)
	}
	var now []protocol.GhLabel
	fail := func(err error) ([]protocol.GhLabel, string) {
		// Some may have changed before it failed.
		g.later(kind)
		return nil, err.Error()
	}
	if len(add) > 0 {
		// -f labels[]=… sends a JSON array of plain strings: no @file reading, no {owner} filling in.
		args := []string{"api", "--method", "POST", path}
		for _, l := range add {
			args = append(args, "-f", "labels[]="+l)
		}
		out, err := g.run(append(args, "--jq", jq), g.dir, 0, as.env())
		if err != nil {
			return fail(err)
		}
		now = parse(out)
	}
	for _, l := range remove {
		out, err := g.run([]string{"api", "--method", "DELETE", path + "/" + url.PathEscape(l), "--jq", jq}, g.dir, 0, as.env())
		if err != nil {
			// Someone took it off already, which is what was asked for.
			if labelGone.MatchString(err.Error()) {
				continue
			}
			return fail(err)
		}
		now = parse(out)
	}
	if now == nil {
		out, err := g.run([]string{"api", path + "?per_page=100", "--jq", jq}, g.dir, 0, nil)
		if err != nil {
			return fail(err)
		}
		now = parse(out)
	}
	// The board shows them at once, before the next look at GitHub (see relabel).
	at := g.ms()
	g.mu.Lock()
	g.relabeled[kind+":"+strconv.Itoa(n)] = relabel{labels: now, at: at}
	if kind == "issue" {
		g.issues.Items = relabelItems(g, "issue", g.issues.Items, at, func(i *protocol.GhIssue) (float64, *[]protocol.GhLabel) { return i.Number, &i.Labels })
		g.sendIssues()
	} else {
		g.pulls.Items = relabelItems(g, "pull", g.pulls.Items, at, func(p *protocol.GhPull) (float64, *[]protocol.GhLabel) { return p.Number, &p.Labels })
		g.sendPulls()
	}
	g.mu.Unlock()
	g.later(kind)
	return now, ""
}

// relabelItems keeps labels just changed here over a list asked for before the change; a list asked
// for after it is believed, and the change forgotten. Call it with g.mu held.
func relabelItems[T any](g *GitHub, kind string, items []T, asked int64, of func(*T) (float64, *[]protocol.GhLabel)) []T {
	out := slices.Clone(items)
	for i := range out {
		n, labels := of(&out[i])
		key := kind + ":" + strconv.FormatFloat(n, 'f', -1, 64)
		r, ok := g.relabeled[key]
		if !ok {
			continue
		}
		if r.at < asked {
			delete(g.relabeled, key)
			continue
		}
		*labels = r.labels
	}
	return out
}

// Claim is a worker taking an issue: it moves to In progress on the board at once, and is assigned
// on GitHub to `as` (else the office's own gh), which keeps it there. It returns why GitHub wouldn't
// assign it (and the card goes back), or "".
func (g *GitHub) Claim(issue int, as *As) string {
	answered := g.claims.Take(issue)
	g.showClaims()
	if _, err := g.run([]string{"issue", "edit", strconv.Itoa(issue), "--add-assignee", "@me"}, g.dir, 0, as.env()); err != nil {
		answered(false, 0)
		g.showClaims()
		return err.Error()
	}
	answered(true, g.ms())
	// For its assignee's name. A look already under way was asked before it was assigned, so look again after it.
	go func() {
		g.refreshIssues()
		if g.claims.Has(issue) {
			g.refreshIssues()
		}
	}()
	return ""
}

func (g *GitHub) showClaims() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.issues.Items = g.claims.Mark(g.issues.Items, 0)
	g.sendIssues()
}

// refreshIssues asks GitHub for the issues. With a look already under way it waits for that one,
// which may have been asked before whatever just changed.
func (g *GitHub) refreshIssues() {
	g.mu.Lock()
	if wait := g.listing; wait != nil {
		g.mu.Unlock()
		<-wait
		return
	}
	done := make(chan struct{})
	g.listing = done
	g.issues.Loading = true
	g.sendIssues()
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.listing = nil
		g.mu.Unlock()
		close(done)
	}()
	asked := g.ms()
	// Open and closed separately, so old open issues are never crowded out by recent closed ones.
	const fields = "number,title,state,url,author,labels,assignees,createdAt,updatedAt,body,comments"
	var outs [2]string
	var errs [2]error
	var wg sync.WaitGroup
	wg.Add(2)
	for i, args := range [][]string{{"issue", "list", "--state", "open", "--limit", "300", "--json", fields}, {"issue", "list", "--state", "closed", "--limit", "40", "--json", fields}} {
		go func() { defer wg.Done(); outs[i], errs[i] = g.run(args, g.dir, 0, nil) }()
	}
	wg.Wait()
	fetched := []protocol.GhIssue{}
	err := firstErr(errs[:])
	for i := 0; err == nil && i < 2; i++ {
		var list []obj
		if list, err = parseList(outs[i]); err == nil {
			for _, o := range list {
				fetched = append(fetched, issueOf(o))
			}
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		g.issues.Loading, g.issues.Error, g.issues.FetchedAt = false, ptr(err.Error()), float64(g.ms())
	} else {
		items := relabelItems(g, "issue", fetched, asked, func(i *protocol.GhIssue) (float64, *[]protocol.GhLabel) { return i.Number, &i.Labels })
		g.issues = Issues{Items: g.claims.Mark(items, asked), FetchedAt: float64(g.ms())}
	}
	g.sendIssues()
}

func (g *GitHub) refreshPulls() {
	g.mu.Lock()
	if g.pulls.Loading {
		g.mu.Unlock()
		return
	}
	g.pulls.Loading = true
	g.sendPulls()
	g.mu.Unlock()
	asked := g.ms()
	var lists [3][]obj
	var errs [3]error
	var wg sync.WaitGroup
	wg.Add(3)
	for i, s := range []struct {
		state string
		limit int
	}{{"open", 150}, {"merged", 30}, {"closed", 40}} {
		go func() { defer wg.Done(); lists[i], errs[i] = g.listPulls(s.state, s.limit) }()
	}
	wg.Wait()
	err := firstErr(errs[:])
	fetched := []protocol.GhPull{}
	if err == nil {
		// --state closed includes merged PRs; keep only the ones closed without merging.
		seen := map[float64]bool{}
		var all []obj
		noURL := false
		for _, l := range lists {
			for _, p := range l {
				n := num(p["number"])
				if seen[n] {
					continue
				}
				seen[n] = true
				all = append(all, p)
				if u, ok := p["url"].(string); !ok || u == "" {
					noURL = true
				}
			}
		}
		repo := ""
		if noURL {
			if r, err := g.RepoInfo(); err == nil {
				repo = r.NameWithOwner
			}
		}
		for _, p := range all {
			fetched = append(fetched, pullOf(p, repo))
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		g.pulls.Loading, g.pulls.Error, g.pulls.FetchedAt = false, ptr(err.Error()), float64(g.ms())
	} else {
		items := relabelItems(g, "pull", fetched, asked, func(p *protocol.GhPull) (float64, *[]protocol.GhLabel) { return p.Number, &p.Labels })
		g.pulls = Pulls{Items: items, FetchedAt: float64(g.ms())}
	}
	g.sendPulls()
}

// listPulls lists PRs in one state; a field this gh doesn't know is left out, unless the board can't
// do without it.
func (g *GitHub) listPulls(state string, limit int) ([]obj, error) {
	fields := slices.Clone(pullListFields)
	for {
		out, err := g.run([]string{"pr", "list", "--state", state, "--limit", strconv.Itoa(limit), "--json", joinComma(fields)}, g.dir, 0, nil)
		if err == nil {
			return parseList(out)
		}
		m := unsupported.FindStringSubmatch(trimSpace(err.Error()))
		if m == nil || slices.Contains(requiredPullFields, m[1]) || !slices.Contains(fields, m[1]) {
			return nil, err
		}
		fields = slices.DeleteFunc(fields, func(f string) bool { return f == m[1] })
	}
}

// Review posts a review that only comments (the meeting room's review panel) on a pull request,
// its body read from file: the review's URL.
func (g *GitHub) Review(n int, file string, as *As) (string, error) {
	// -F reads @file's contents as the value; {owner}/{repo} are filled in from the checkout's remote.
	out, err := g.run([]string{"api", "--method", "POST", "repos/{owner}/{repo}/pulls/" + strconv.Itoa(n) + "/reviews", "-F", "body=@" + file, "-f", "event=COMMENT", "--jq", ".html_url"}, g.dir, 60*time.Second, as.env())
	if err != nil {
		return "", err
	}
	go g.refreshPulls()
	return strings.TrimSpace(out), nil
}
