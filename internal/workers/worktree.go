package workers

// A worker's own worktree (src/server/workers/worktree.ts): making one as it's hired, keeping its
// branch up to date, noticing one deleted from under it and putting it back, and what becomes of
// it when the worker goes home. Workers across repositories (a workspace with a worktree of
// several floors' projects) aren't in this office yet: one kept in workers.json is left as it is.

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

// watchEvery is how often a worker's folder is looked at, for one deleted or put back by hand.
const watchEvery = 10 * time.Second

// acrossRepos is what the office says to a worker across repositories, which it can't look after yet.
const acrossRepos = "working across repositories isn't in this office yet"

// Trees is the git plumbing for the floor's worktrees.
func (m *Manager) Trees() *worktrees.Trees { return m.trees }

// cwd is where a worker works: its worktree, a workspace for a worker across repositories, or the
// project itself.
func (m *Manager) cwd(info *protocol.WorkerInfo) string {
	if rel := worktrees.WorkspaceOf(info); rel != "" {
		return filepath.Join(m.o.Dir, rel)
	}
	return m.o.Dir
}

// newWorktree makes the worktree of a worker about to be hired; m.mu is held.
func (m *Manager) newWorktree(name, id string) (*protocol.WorkerInfoWorktree, string) {
	made, err := m.trees.Create(strings.ToLower(name) + "-" + id[:4])
	if err != "" {
		return nil, err
	}
	if made.Note != "" {
		text := "🌿 " + name + "'s worktree " + made.Note
		m.emit(func(e Events) { e.Toast(text, "info") })
	}
	wt := &protocol.WorkerInfoWorktree{Path: made.Path, Branch: made.Branch, Base: made.Base}
	if made.From != "" {
		wt.From = &made.From
	}
	return wt, ""
}

// lostMessage is what starting a worker whose worktree was deleted says instead.
func lostMessage(info *protocol.WorkerInfo) string {
	return info.Name + "'s worktree " + worktrees.WorkspaceOf(info) + " was deleted outside agent-office — rebuild it or send " + info.Name + " home from its desk"
}

// checkLost says whether the folder a worker works in is gone: deleted outside the office. It's
// then marked lost (WorkerInfo.lost) for whoever comes to its desk, instead of failing to start
// over and over; once the folder is back, it isn't any more. m.mu is held.
func (m *Manager) checkLost(w *worker, recheck bool) bool {
	info := &w.info
	if info.Worktree == nil || exists(m.cwd(info)) {
		if info.Lost != nil {
			info.Lost = nil
			m.update(w)
		}
		return false
	}
	// Where its branch is only changes by hand: looked at again when someone tries to start it.
	if info.Lost != nil && !recheck {
		return true
	}
	if b := m.trees.BranchState(info.Worktree.Branch); info.Lost == nil || info.Lost.Branch != b {
		info.Lost = &protocol.WorkerInfoLost{Branch: b}
		m.update(w)
	}
	return true
}

// watchLoop looks at every worker's folder now and then: a worktree deleted under a worker marks
// it lost, and one put back by hand (git worktree add at the same place) sets an asleep worker back
// to work.
func (m *Manager) watchLoop() {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
		}
		m.mu.Lock()
		for _, w := range m.list() {
			if w.info.Worktree == nil || w.rebuilding {
				continue
			}
			was := w.info.Lost != nil
			if !m.checkLost(w, false) && was && !isRunning(w) && !m.closing {
				m.resume(w, "")
			}
		}
		m.mu.Unlock()
	}
}

// syncBranch keeps worktree.branch on the branch the worktree is actually on. Agents often make
// their own (git checkout -b fix-x, because the task or the repo's CLAUDE.md says to) and open the
// pull request from there, and sending it home goes by it. A meeting's worktree stays the
// meeting's, and a worker across repositories keeps the branch it was given in each. Git is asked
// off the lock; m.mu is held.
func (m *Manager) syncBranch(w *worker) {
	wt := w.info.Worktree
	if wt == nil || w.info.Meeting != nil || len(w.info.Repos) > 0 {
		return
	}
	was := *wt
	go func() {
		now, moved := m.current(was)
		if !moved {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		// Sent home meanwhile, or another look got there first.
		if m.workers[w.info.Id] != w || w.info.Worktree == nil || !sameWorktree(*w.info.Worktree, was) {
			return
		}
		w.info.Worktree = &now
		m.update(w)
		m.persist()
	}()
}

// current is a worktree on the branch it's on now, with the office's own branch kept in made, and
// whether that's moved.
func (m *Manager) current(wt protocol.WorkerInfoWorktree) (protocol.WorkerInfoWorktree, bool) {
	live := m.trees.BranchOf(worktrees.RefOf(&wt))
	if live == "" {
		return wt, false
	}
	made := deref(wt.Made)
	if made == "" && live != wt.Branch {
		made = wt.Branch
	}
	// Back on it, or renamed it (git branch -m fix-x): the branch it's on is the office's own.
	if made == live || (made != "" && m.trees.RenamedTo(made, live)) {
		made = ""
	}
	if live == wt.Branch && made == deref(wt.Made) {
		return wt, false
	}
	wt.Branch, wt.Made = live, nil
	if made != "" {
		wt.Made = &made
	}
	return wt, true
}

func sameWorktree(a, b protocol.WorkerInfoWorktree) bool {
	return a.Path == b.Path && a.Branch == b.Branch && a.Base == b.Base && deref(a.From) == deref(b.From) && deref(a.Made) == deref(b.Made)
}

// InspectWorktree is what a worker's worktree holds, so whoever sends it home knows what deleting
// it would lose; nil for a worker without one.
func (m *Manager) InspectWorktree(id string) *protocol.WorktreeState {
	m.mu.Lock()
	w := m.workers[id]
	if w == nil || w.info.Worktree == nil || len(w.info.Repos) > 0 {
		m.mu.Unlock()
		return nil
	}
	was := *w.info.Worktree
	m.mu.Unlock()
	wt := was
	if now, moved := m.current(was); moved {
		wt = now
		m.mu.Lock()
		if m.workers[id] == w && w.info.Worktree != nil && sameWorktree(*w.info.Worktree, was) {
			w.info.Worktree = &now
			m.update(w)
			m.persist()
		}
		m.mu.Unlock()
	}
	s := m.trees.Inspect(worktrees.RefOf(&wt), "")
	return &s
}

// SendHome deals with the worktree of a worker just sent home (see Kill): cleanup, or with no
// choice given (""), the worktree and branch go only when they hold no work, where landed (its
// merged pull request's head commit) is work delivered. It returns a line for the team about it.
func (m *Manager) SendHome(info protocol.WorkerInfo, cleanup worktrees.Cleanup, landed string) (note, errText string) {
	// A meeting's worktree is everyone at the table's: the meeting tidies it away once they've all gone.
	if info.Worktree == nil || info.Meeting != nil {
		return "", ""
	}
	name := info.Name
	if len(info.Repos) > 0 {
		return "Kept " + name + "'s worktrees and branch " + info.Worktree.Branch + " — " + acrossRepos, ""
	}
	// On the branch its work is on, should it have switched since it last came to rest.
	wt, _ := m.current(*info.Worktree)
	ref := worktrees.RefOf(&wt)
	if cleanup == "" {
		if work := worktrees.DescribeWork(m.trees.Inspect(ref, landed)); work != "" {
			return "Kept " + name + "'s worktree and branch " + wt.Branch + " — it has " + work, ""
		}
		cleanup = worktrees.All
	}
	if cleanup == worktrees.Keep {
		return "Kept " + name + "'s worktree and branch " + wt.Branch, ""
	}
	gone := ref
	kept := ""
	if cleanup == worktrees.All && ref.Made != "" {
		if !m.trees.HasBranch(ref.Made) {
			// The agent deleted the office's branch (a rename is followed, see current), so git
			// can't say whether the one it's on is its own or was there before it: that one stays.
			cleanup = worktrees.Worktree
		} else {
			// The office's own branch stays while it has commits that no remote, the project's
			// checkout or the branch it's on has.
			work := m.trees.WouldLose(ref.Made, ref.Branch)
			if work != "" {
				kept = " and kept branch " + ref.Made + " — it has " + work
			}
			// A branch it made itself goes with it; one that was there before it (main, say)
			// isn't the office's to delete.
			switch {
			case m.trees.MadeSince(ref.Branch, ref.Made):
				if work != "" {
					gone.Made = ""
				}
			case work != "":
				cleanup = worktrees.Worktree
			default:
				gone = worktrees.Ref{Path: ref.Path, Branch: ref.Made, Base: ref.Base}
			}
		}
	}
	if err := m.trees.Remove(gone, cleanup); err != "" {
		return "", "Couldn't delete " + name + "'s worktree: " + err
	}
	if cleanup == worktrees.Worktree {
		if kept == "" {
			kept = " and kept branch " + wt.Branch
		}
		return "Deleted " + name + "'s worktree" + kept, ""
	}
	if kept != "" {
		kept = "," + kept
	}
	return "Deleted " + name + "'s worktree and branch " + gone.Branch + kept, ""
}

// Rebuild puts a lost worker's worktree back where it was (see Trees.Restore) and starts it again,
// carrying on its conversation. Everyone else who worked there gets back to work with it. It says
// whether it rebuilt anything, with a note on where a branch came back from (or why there was
// nothing to do), or what went wrong.
func (m *Manager) Rebuild(id string) (rebuilt bool, note, errText string) {
	m.mu.Lock()
	w := m.workers[id]
	if w == nil {
		m.mu.Unlock()
		return false, "", "No such worker"
	}
	info := &w.info
	switch {
	case info.Worktree == nil:
		m.mu.Unlock()
		return false, "", info.Name + " works in the main checkout"
	case len(info.Repos) > 0:
		m.mu.Unlock()
		return false, "", "Couldn't rebuild " + info.Name + "'s worktrees: " + acrossRepos
	case w.rebuilding:
		m.mu.Unlock()
		return false, "", ""
	}
	folder := m.cwd(info)
	// Whoever the folder was deleted from under: this worker, and anyone else working there.
	var stranded []*worker
	for _, o := range m.list() {
		if o.info.Worktree != nil && m.cwd(&o.info) == folder && (o.info.Lost != nil || m.checkLost(o, false)) {
			stranded = append(stranded, o)
		}
	}
	name, ref := info.Name, worktrees.RefOf(info.Worktree)
	var froms []string
	if !exists(folder) {
		w.rebuilding = true
		m.mu.Unlock()
		from, err := m.trees.Restore(ref)
		m.mu.Lock()
		w.rebuilding = false
		if err != "" {
			m.mu.Unlock()
			return false, "", "Couldn't rebuild " + name + "'s worktree: " + err
		}
		switch from {
		case protocol.LostBranchOrigin:
			froms = append(froms, ref.Branch+" came back from origin")
		case protocol.LostBranchGone:
			froms = append(froms, ref.Branch+" was deleted too, so it starts again from where it began")
		}
	}
	defer m.mu.Unlock()
	for _, o := range stranded {
		if m.workers[o.info.Id] == o && !m.checkLost(o, false) {
			m.restartIn(o)
		}
	}
	if len(stranded) == 0 {
		if m.workers[id] == w && !isRunning(w) {
			m.resume(w, "")
		}
		return false, name + "'s worktree is already there", ""
	}
	return true, strings.Join(froms, "; "), ""
}

// restartIn starts a worker in its folder again: an asleep one wakes up, and one whose process was
// left running in the folder deleted from under it starts over in the new one, carrying on its
// conversation; m.mu is held.
func (m *Manager) restartIn(w *worker) {
	if proc, session := w.proc, w.acp; proc != nil || session != nil {
		if midTurn(w) {
			w.interrupted = true
		}
		// Gone before it exits, so the exit handler knows it was the office and stays quiet.
		w.proc, w.acp = nil, nil
		if proc != nil {
			proc.Kill()
			m.exited(w)
		}
		if session != nil {
			session.Close()
		}
	}
	m.resume(w, "")
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
