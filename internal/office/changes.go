package office

// The Changes window at a desk: what a worker changed, and committing, discarding or opening a pull
// request for it (src/server/ws/handlers/changes.ts, and GET /api/changes/file from
// src/server/http/routes/files.ts). A worker across repositories isn't ported, so only a worker's
// own floor's checkout is shown; commits and pull requests are made as the office's own git and gh
// until everyone's own sign-ins are ported.

import (
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/kritnambutt/agent-office/internal/changes"
	"github.com/kritnambutt/agent-office/internal/github"
	"github.com/kritnambutt/agent-office/internal/httpapi"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/serial"
)

func init() {
	handle(map[string]handler{
		"changes.watch":   changesWatch,
		"changes.unwatch": changesUnwatch,
		"changes.diff":    changesDiff,
		"changes.commit":  changesCommit,
		"changes.discard": changesDiscard,
		"changes.pr":      changesPR,
	})
}

// openChanges follows what each worker on f changes, for whoever has its window open.
func (o *Office) openChanges(f *Floor) {
	f.changesOut = serial.New()
	branch := ""
	if f.project.Branch != nil {
		branch = *f.project.Branch
	}
	f.changes = changes.New(f.dir, branch, func(id string) *changes.Target {
		w, ok := f.workers.Get(id)
		if !ok {
			return nil
		}
		t := &changes.Target{Name: w.Name, Cwd: f.dir}
		if w.Worktree != nil {
			t.Cwd, t.Rel, t.WorktreeBase = filepath.Join(f.dir, w.Worktree.Path), w.Worktree.Path, w.Worktree.Base
		}
		return t
	}, func(branch string) *changes.PR {
		return openPull(f, branch)
	}, changes.Events{
		State: func(s protocol.ChangesState, ids []string) {
			f.changesOut.Push(func() {
				o.mu.Lock()
				defer o.mu.Unlock()
				frame := encode(protocol.ChangesMsg{T: "changes", State: s})
				for _, c := range o.clients {
					for _, id := range ids {
						if c.id == id {
							c.send(frame, false)
						}
					}
				}
			})
		},
		Toast: func(text, level string) {
			f.changesOut.Push(func() {
				o.mu.Lock()
				defer o.mu.Unlock()
				o.toastFloor(f, text, level)
			})
		},
		RefreshGitHub: func() { go f.github.Refresh() },
	})
}

// closeChanges stops following f's workers.
func (f *Floor) closeChanges() {
	if f.changes == nil {
		return
	}
	f.changes.Stop()
	f.changesOut.Close()
}

// openPull is an open pull request whose head is branch, from f's board.
func openPull(f *Floor, branch string) *changes.PR {
	for _, p := range f.github.Pulls().Items {
		if p.State == "OPEN" && p.HeadRefName == branch {
			return &changes.PR{Number: p.Number, Url: p.Url}
		}
	}
	return nil
}

// changesWorker is the worker a message is about, with its floor, if there is one; a worker across
// repositories' other checkouts aren't ported.
func (o *Office) changesWorker(msg Msg) (*Floor, string) {
	if r, ok := msg["repo"].(string); ok && r != "" {
		return nil, ""
	}
	f, w, ok := o.workerOf(msg["workerId"])
	if !ok {
		return nil, ""
	}
	return f, w.Id
}

func changesWatch(o *Office, c *Client, msg Msg) {
	if f, id := o.changesWorker(msg); f != nil {
		f.changes.Watch(id, c.id)
	}
}

func changesUnwatch(o *Office, c *Client, msg Msg) {
	id := str(msg["workerId"], 32)
	// Its worker may have gone home already; stop watching wherever it was.
	for _, f := range o.floors {
		f.changes.Unwatch(id, c.id)
	}
}

func changesDiff(o *Office, c *Client, msg Msg) {
	id := str(msg["workerId"], 32)
	file := str(msg["path"], 4096)
	var repo *string
	if r := str(msg["repo"], 128); r != "" {
		repo = &r
	}
	reply := protocol.ServerChangesDiffMsg{T: "changes.diff", WorkerId: id, Repo: repo, Path: file}
	f := o.workerFloor(id)
	if f == nil || repo != nil {
		why := "No such worker"
		reply.Error = &why
		o.sendTo(c, reply)
		return
	}
	go func() {
		diff, truncated, why := f.changes.Diff(id, file)
		reply.Diff, reply.Truncated = diff, truncated
		if why != "" {
			reply.Error = &why
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		o.sendTo(c, reply)
	}()
}

// changesDo runs a commit, discard or pull request off the office's lock, and tells c why it
// couldn't.
func (o *Office) changesDo(c *Client, fn func() string) {
	go func() {
		why := fn()
		o.mu.Lock()
		defer o.mu.Unlock()
		o.warn(c, why)
	}()
}

func changesCommit(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if f, id := o.changesWorker(msg); f != nil {
		message := str(msg["message"], 5000)
		// Committed as whoever pressed it: their GitHub name and email, once they've signed in to it.
		env := o.gitEnv(c)
		o.changesDo(c, func() string { return f.changes.Commit(id, message, who, env) })
	}
}

func changesDiscard(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if f, id := o.changesWorker(msg); f != nil {
		var file *string
		if p, ok := msg["path"].(string); ok {
			p = str(p, 4096)
			file = &p
		}
		o.changesDo(c, func() string { return f.changes.Discard(id, file, who) })
	}
}

func changesPR(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if f, id := o.changesWorker(msg); f != nil {
		title, body := str(msg["title"], 300), str(msg["body"], 20000)
		o.withGitHub(c, func(as *github.As) {
			var env []string
			if as != nil {
				env = as.Env
			}
			o.changesDo(c, func() string { return f.changes.PullRequest(id, title, body, who, env) })
		}, nil)
	}
}

// serveChangedFile is GET /api/changes/file?floor=&worker=&path=&side=old|new: a changed picture in
// the Changes window, before or after the worker's edits.
func (o *Office) serveChangedFile(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	o.mu.Lock()
	f := o.floor(q.Get("floor"))
	o.mu.Unlock()
	if r.Method != http.MethodGet {
		httpapi.Send(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}
	id, file, side := httpapi.Str(q.Get("worker"), 32), httpapi.Str(q.Get("path"), 4096), q.Get("side")
	if id == "" || file == "" || (side != "old" && side != "new") {
		httpapi.Send(w, http.StatusBadRequest, map[string]string{"error": "Bad request"})
		return
	}
	if f == nil {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such floor"})
		return
	}
	if _, ok := f.workers.Get(id); !ok || q.Get("repo") != "" {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such worker"})
		return
	}
	img := f.changes.File(id, file, side)
	if img.Error != "" {
		httpapi.Send(w, img.Status, map[string]string{"error": img.Error})
		return
	}
	h := w.Header()
	h.Set("content-type", img.Type)
	h.Set("content-length", strconv.Itoa(len(img.Body)))
	// The worker may change it again any moment.
	h.Set("cache-control", "no-store")
	h.Set("x-content-type-options", "nosniff")
	h.Set("content-security-policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("cross-origin-resource-policy", "same-origin")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img.Body)
}
