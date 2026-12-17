package office

// A floor's GitHub boards in the office (src/server/ws/handlers/github.ts, what src/server/floor.ts
// does with them, and the issue and PR windows' /api/gh/* in src/server/http/routes/github.ts).
// Everything runs as the office's own gh until everyone's own GitHub sign-ins are ported.

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/github"
	"github.com/kritnambutt/agent-office/internal/httpapi"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	// A floor with people on it, or work under way, keeps its boards fresh; the others check in now and then.
	boardsEvery     = 90 * time.Second
	boardsIdleEvery = 10 * time.Minute
	ghCommentMax    = 65536
	ghLabelMax      = 100
)

func init() {
	handle(map[string]handler{
		"gh.refresh": ghRefresh,
		"gh.merge":   ghMerge,
		"gh.comment": ghComment,
		"gh.close":   ghClose,
		"gh.labels":  ghLabels,
	})
}

// openGitHub opens a floor's boards and looks at GitHub.
func (o *Office) openGitHub(f *Floor) {
	f.merges = github.NewMergeWatch()
	f.github = github.New(f.dir, o.gh, func(s github.Issues) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.toFloor(f, protocol.GhIssuesMsg{T: "gh.issues", State: s}, false)
	}, func(s github.Pulls) { o.pullsChanged(f, s) })
	f.boardsStop = make(chan struct{})
	go f.github.Refresh()
	go func() {
		t := time.NewTicker(boardsEvery)
		defer t.Stop()
		for {
			select {
			case <-f.boardsStop:
				return
			case <-t.C:
				o.mu.Lock()
				busy := o.floorBusy(f)
				o.mu.Unlock()
				if busy || time.Since(time.UnixMilli(int64(f.github.Issues().FetchedAt))) > boardsIdleEvery {
					f.github.Refresh()
				}
			}
		}
	}()
}

// ghRunner runs the GitHub CLI: the office's own runner (tests fake it), else the one on the PATH.
func (o *Office) ghRunner() github.Runner {
	if o.gh != nil {
		return o.gh
	}
	return github.Gh
}

// closeGitHub stops a floor's boards.
func (f *Floor) closeGitHub() {
	if f.github == nil {
		return
	}
	close(f.boardsStop)
	f.github.Stop()
}

// floorBusy: someone is on f, or work is under way there. o.mu is held.
func (o *Office) floorBusy(f *Floor) bool {
	for _, c := range o.clients {
		if c.peer.Floor != nil && *c.peer.Floor == f.id {
			return true
		}
	}
	// In the middle of a turn: booting, working, or waiting on an answer (isBusy in src/shared/status.ts).
	if slices.ContainsFunc(f.workers.List(), func(w protocol.WorkerInfo) bool {
		return w.Status == "starting" || w.Status == "working" || w.Status == "needs_input"
	}) {
		return true
	}
	return slices.ContainsFunc(f.queue.State().Tasks, func(t protocol.QueueTask) bool { return t.Status != "done" })
}

// pullsChanged is a fresh pull request board: it goes out, the queue links its tasks' PRs, and
// the gong rings for the ones that merged since the last look.
func (o *Office) pullsChanged(f *Floor, s github.Pulls) {
	f.queue.OnPulls(s.Items)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.toFloor(f, protocol.GhPullsMsg{T: "gh.pulls", State: s}, false)
	if s.Loading || s.Error != nil {
		return
	}
	// A worker may have opened one from a branch it made itself, mid-turn or from a shell.
	f.workers.SyncBranches()
	for _, p := range f.merges.Look(s.Items) {
		o.toastFloor(f, "🎉 PR #"+prNumber(p.Number)+" merged: "+p.Title, "info")
		o.merged(f, p.Number, "")
	}
	o.sendLandedHome(f)
}

// merged: pull request n merged (by someone, from the PR window). The gong rings, once per PR.
func (o *Office) merged(f *Floor, n float64, by string) {
	if !f.merges.Ring(n) {
		return
	}
	g := protocol.ServerGongMsg{T: "gong", Why: protocol.GongWhyMerged, Pr: &n}
	if by != "" {
		g.By = &by
	}
	o.toFloor(f, g, false)
}

func prNumber(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

func ghRefresh(o *Office, c *Client, msg Msg) {
	if f := o.floorOf(c); f != nil {
		go f.github.Refresh()
	}
}

// ghNumber is msg's number when it's a whole number above 0.
func ghNumber(msg Msg) (int, bool) {
	n, ok := msg["number"].(float64)
	if !ok || n <= 0 || n != float64(int64(n)) || n > 1<<53 {
		return 0, false
	}
	return int(n), true
}

func ghMerge(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	n, ok := ghNumber(msg)
	method, _ := msg["method"].(string)
	if f == nil || !ok || !slices.Contains([]string{"squash", "merge", "rebase"}, method) {
		return
	}
	deleteBranch, auto := msg["deleteBranch"] == true, msg["auto"] == true
	o.withGitHub(c, func(as *github.As) {
		go func() {
			err := f.github.Merge(n, method, deleteBranch, auto, as)
			o.mu.Lock()
			defer o.mu.Unlock()
			reply := protocol.GhMergedMsg{T: "gh.merged", Number: float64(n)}
			if err != "" {
				reply.Error = &err
			}
			o.sendTo(c, reply)
			if err != "" {
				return
			}
			if auto {
				o.toastFloor(f, who+" set PR #"+strconv.Itoa(n)+" to merge once its checks pass", "info")
				return
			}
			o.toastFloor(f, "🎉 "+who+" merged PR #"+strconv.Itoa(n), "info")
			// An auto-merge rings once GitHub gets round to it and the boards see it merged.
			o.merged(f, float64(n), who)
		}()
	}, func(why string) { o.sendTo(c, protocol.GhMergedMsg{T: "gh.merged", Number: float64(n), Error: &why}) })
}

func ghKind(msg Msg) string {
	if msg["kind"] == "pull" {
		return "pull"
	}
	return "issue"
}

func what(kind string) string {
	if kind == "pull" {
		return "PR"
	}
	return "issue"
}

func ghComment(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	n, ok := ghNumber(msg)
	kind := ghKind(msg)
	if f == nil || !ok {
		return
	}
	body, _ := msg["body"].(string)
	// Refused rather than cut short: a comment that silently lost its end would read as finished.
	invalid := ""
	if strings.TrimSpace(body) == "" {
		invalid = "The comment is empty"
	} else if len(utf16.Encode([]rune(body))) > ghCommentMax {
		invalid = "GitHub takes comments of up to " + strconv.Itoa(ghCommentMax) + " characters"
	}
	if invalid != "" {
		o.sendTo(c, protocol.GhCommentedMsg{T: "gh.commented", Kind: kind, Number: float64(n), Error: &invalid})
		return
	}
	o.withGitHub(c, func(as *github.As) {
		go func() {
			comment, err := f.github.Comment(kind, n, body, as)
			o.mu.Lock()
			defer o.mu.Unlock()
			reply := protocol.GhCommentedMsg{T: "gh.commented", Kind: kind, Number: float64(n), Comment: comment}
			if err != "" {
				reply.Error = &err
			}
			o.sendTo(c, reply)
			if comment != nil {
				o.toastFloor(f, "💬 "+who+" commented on "+what(kind)+" #"+strconv.Itoa(n), "info")
			}
		}()
	}, func(why string) {
		o.sendTo(c, protocol.GhCommentedMsg{T: "gh.commented", Kind: kind, Number: float64(n), Error: &why})
	})
}

func ghClose(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	n, ok := ghNumber(msg)
	kind, _ := msg["kind"].(string)
	if f == nil || !ok || (kind != "issue" && kind != "pull") {
		return
	}
	reason := "completed"
	if msg["reason"] == "not planned" {
		reason = "not planned"
	}
	comment := strings.TrimSpace(str(msg["comment"], 20000))
	deleteBranch := msg["deleteBranch"] == true
	o.withGitHub(c, func(as *github.As) {
		go func() {
			err := f.github.Close(kind, n, comment, reason, deleteBranch, as)
			o.mu.Lock()
			defer o.mu.Unlock()
			reply := protocol.GhClosedMsg{T: "gh.closed", Kind: kind, Number: float64(n)}
			if err != "" {
				reply.Error = &err
			}
			o.sendTo(c, reply)
			if err != "" {
				return
			}
			if kind == "pull" {
				o.toastFloor(f, who+" closed PR #"+strconv.Itoa(n)+" without merging", "info")
				return
			}
			// Nobody should be seated for an issue that's closed.
			text := who + " closed issue #" + strconv.Itoa(n)
			if reason == "not planned" {
				text += " as not planned"
			}
			if f.queue.DropIssue(n) {
				text += " and took it off the queue"
			}
			o.toastFloor(f, text, "info")
		}()
	}, func(why string) {
		o.sendTo(c, protocol.GhClosedMsg{T: "gh.closed", Kind: kind, Number: float64(n), Error: &why})
	})
}

func ghLabels(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	n, ok := ghNumber(msg)
	kind, _ := msg["kind"].(string)
	if f == nil || !ok || (kind != "issue" && kind != "pull") {
		return
	}
	names := func(v any) []string {
		var out []string
		for _, l := range asList(v) {
			s := str(l, ghLabelMax+1)
			if s != "" && len(utf16.Encode([]rune(s))) <= ghLabelMax && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		if len(out) > 100 {
			out = out[:100]
		}
		return out
	}
	add := names(msg["add"])
	remove := slices.DeleteFunc(names(msg["remove"]), func(l string) bool { return slices.Contains(add, l) })
	if len(add) == 0 && len(remove) == 0 {
		e := "No labels to change"
		o.sendTo(c, protocol.GhLabeledMsg{T: "gh.labeled", Kind: kind, Number: float64(n), Error: &e})
		return
	}
	o.withGitHub(c, func(as *github.As) {
		go func() {
			labels, err := f.github.SetLabels(kind, n, add, remove, as)
			o.mu.Lock()
			defer o.mu.Unlock()
			reply := protocol.GhLabeledMsg{T: "gh.labeled", Kind: kind, Number: float64(n), Labels: labels}
			if err != "" {
				reply.Error = &err
			}
			o.sendTo(c, reply)
			if labels != nil {
				var changes []string
				for _, l := range add {
					changes = append(changes, "+"+l)
				}
				for _, l := range remove {
					changes = append(changes, "−"+l)
				}
				o.toastFloor(f, "🏷️ "+who+" labeled "+what(kind)+" #"+strconv.Itoa(n)+": "+strings.Join(changes, " "), "info")
			}
		}()
	}, func(why string) {
		o.sendTo(c, protocol.GhLabeledMsg{T: "gh.labeled", Kind: kind, Number: float64(n), Error: &why})
	})
}

// serveGitHub answers the issue and PR windows: an issue or PR in full, a PR's diff, and the repo's
// labels (/api/gh/*), for someone signed in.
func (o *Office) serveGitHub(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	f := o.floor(r.URL.Query().Get("floor"))
	o.mu.Unlock()
	p := r.URL.Path
	n, err := strconv.Atoi(r.URL.Query().Get("number"))
	if p != "/api/gh/labels" && (err != nil || n <= 0) {
		httpapi.Send(w, http.StatusBadRequest, map[string]string{"error": "Bad number"})
		return
	}
	if f == nil {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such floor"})
		return
	}
	// "You" on comments is your own GitHub login once you've signed in to it.
	me := ""
	if s := o.http.Auth.FromRequest(r); s != nil && s.Account != nil {
		me = o.signins.GithubLogin(s.Account.ID)
	}
	var out any
	switch p {
	case "/api/gh/pull":
		out, err = f.github.PullDetail(n, me)
	case "/api/gh/issue":
		out, err = f.github.IssueDetail(n, me)
	case "/api/gh/labels":
		out, err = f.github.RepoLabels()
	case "/api/gh/pull/diff":
		var diff string
		if diff, err = f.github.PullDiff(n); err == nil {
			w.Header().Set("content-type", "text/plain; charset=utf-8")
			w.Header().Set("cache-control", "no-store")
			w.Header().Set("x-content-type-options", "nosniff")
			_, _ = w.Write([]byte(diff))
			return
		}
	default:
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	if err != nil {
		httpapi.Send(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	httpapi.Send(w, http.StatusOK, out)
}
