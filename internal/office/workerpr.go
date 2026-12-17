package office

// A worker's pull request from its desk ('worker.pr' in src/server/ws/handlers/workers.ts): its
// branch pushed and a pull request opened for it, or the one it already has, as whoever asks
// (withGitHub).

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/github"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{"worker.pr": workerPrOpen})
}

func workerPrOpen(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f, info, ok := o.workerOf(msg["workerId"])
	if !ok {
		return
	}
	id, name := info.Id, info.Name
	o.withGitHub(c, func(as *github.As) { go o.openWorkerPr(c, f, id, name, who, as) }, nil)
}

func (o *Office) openWorkerPr(c *Client, f *Floor, id, name, who string, as *github.As) {
	var env []string
	if as != nil {
		env = as.Env
	}
	pr, why := f.workers.OpenPr(id, who, env)
	o.mu.Lock()
	if why != "" {
		o.warn(c, why)
		o.mu.Unlock()
		return
	}
	n := strconv.Itoa(pr.Number)
	if pr.Existed {
		o.toastFloor(f, name+"'s branch already has PR #"+n, "info")
	} else {
		o.toastFloor(f, who+" opened PR #"+n+" for "+name, "info")
	}
	if pr.Dirty {
		o.warn(c, name+" still has uncommitted changes in its worktree — they are not in the PR")
	}
	o.mu.Unlock()
	// Put it on the board now rather than at the next poll. A refresh already in flight can miss
	// it, so look again shortly after.
	f.github.Refresh()
	for _, p := range f.github.Pulls().Items {
		if int(p.Number) == pr.Number {
			return
		}
	}
	time.AfterFunc(3*time.Second, func() { f.github.Refresh() })
}

type prRequest struct {
	worker string
	pr     int
	repo   string
}

var (
	prURLAsk = regexp.MustCompile(`(?i)^https?://github\.com/([\w.-]+/[\w.-]+)/pull/(\d+)(?:[/?#].*)?$`)
	prNumAsk = regexp.MustCompile(`^#?\d+$`)
)

// readPrRequest is what POST /office/workers/pr asks: whose pull request (the asking worker's when
// it names none), and which one, or none (unlink: true).
func readPrRequest(b map[string]any) (prRequest, string) {
	var ask prRequest
	if v, ok := b["worker"]; ok {
		s, isText := v.(string)
		if !isText || jsTrim(s) == "" {
			return ask, "worker is a worker name or id"
		}
		ask.worker = jsTrim(s)
	}
	if b["unlink"] == true {
		if _, has := b["pr"]; has {
			return ask, "Give pr or unlink: true, not both"
		}
		return ask, ""
	}
	n := -1.0
	switch v := b["pr"].(type) {
	case float64:
		n = v
	case string:
		text := jsTrim(v)
		if g := prURLAsk.FindStringSubmatch(text); g != nil {
			ask.repo = g[1]
			n, _ = strconv.ParseFloat(g[2], 64)
		} else if prNumAsk.MatchString(text) {
			n, _ = strconv.ParseFloat(strings.TrimPrefix(text, "#"), 64)
		}
	}
	if n < 1 || n != math.Trunc(n) || n > 1<<53-1 {
		return ask, "Say which pull request: pr, its number or its URL (or unlink: true to take the worker's off)"
	}
	ask.pr = int(n)
	return ask, ""
}

// pullOf is pull request n of f's repository, for saying it's a worker's: one the office follows
// (open, or merged lately), or why not.
func (o *Office) pullOf(f *Floor, n int, repo string) (*protocol.WorkerInfoPr, string) {
	here := f.def.Repo
	if repo != "" && here != "" && !strings.EqualFold(repo, here) {
		return nil, "That pull request is in " + repo + ", and this floor is " + here
	}
	num := strconv.Itoa(n)
	var url, state string
	listed := false
	for _, p := range f.github.Pulls().Items {
		if int(p.Number) == n {
			url, state, listed = p.Url, p.State, true
			break
		}
	}
	if !listed {
		out, err := o.ghRunner()([]string{"pr", "view", num, "--json", "url,state"}, f.dir, 30*time.Second, nil)
		var got struct {
			URL   string `json:"url"`
			State string `json:"state"`
		}
		if err == nil {
			err = json.Unmarshal([]byte(out), &got)
		}
		if err != nil {
			return nil, "No pull request #" + num + " here: " + err.Error()
		}
		url, state = got.URL, got.State
	}
	if state == "CLOSED" {
		return nil, "PR #" + num + " was closed without merging"
	}
	// The office follows the open ones and the last ones merged: an older one would look open for good.
	if !listed && state == "MERGED" {
		return nil, "PR #" + num + " merged too long ago for the office to follow: send the worker home by name instead"
	}
	return &protocol.WorkerInfoPr{Number: float64(n), Url: url}, ""
}
