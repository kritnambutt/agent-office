// Package prloop sends a worker's pull request back to it when something on GitHub needs its hand:
// checks failing, a reviewer asking for changes, or a merge conflict with its base. It decides what
// to send and remembers what it sent, so the same problem on the same commit is sent once, and a
// pull request goes back at most MaxRounds times before it's left to a person.
//
// It only decides; the office asks GitHub and types the prompt (internal/office/prloop.go).
package prloop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// MaxRounds is how many times a pull request goes back to its worker before a person is asked.
const MaxRounds = 3

// Kind is what's wrong with a pull request.
type Kind string

const (
	CI       Kind = "ci"
	Review   Kind = "review"
	Conflict Kind = "conflict"
)

// PR is what the decision reads off a pull request.
type PR struct {
	Number int
	// The commit its branch is at; "" when GitHub didn't say.
	Head string
	Base string
	// "pass", "fail", "pending" or "none" (src/shared/protocol/github.ts's GhPull.checks).
	Checks string
	// GitHub's reviewDecision: "CHANGES_REQUESTED", "APPROVED", "REVIEW_REQUIRED" or "".
	Review string
	// GitHub's mergeable: "MERGEABLE", "CONFLICTING" or "UNKNOWN" (or "" when not asked).
	Mergeable string
}

// Record is what was sent for one pull request.
type Record struct {
	Worker string `json:"worker"`
	Rounds int    `json:"rounds"`
	// The problems already sent, each as its key (key).
	Sent   []string `json:"sent"`
	GaveUp bool     `json:"gaveUp,omitempty"`
}

// Decision is what to do about a pull request now.
type Decision struct {
	// Send this kind of problem back to the worker, as round Round of MaxRounds.
	Kind  Kind
	Key   string
	Round int
	// Rounds are spent and a problem is still there: ask a person, once.
	GiveUp bool
}

// problems is what's wrong with pr, the one to fix first first: a conflict holds checks up, and
// a review is answered on code that builds.
func problems(pr PR) []Kind {
	var out []Kind
	if strings.EqualFold(pr.Mergeable, "CONFLICTING") {
		out = append(out, Conflict)
	}
	if pr.Checks == "fail" {
		out = append(out, CI)
	}
	if strings.EqualFold(pr.Review, "CHANGES_REQUESTED") {
		out = append(out, Review)
	}
	return out
}

// key names a problem once: checks and conflicts by the commit they're on, so a push that doesn't
// fix them counts again; a review by itself, since the decision stays until the reviewer looks again.
func key(k Kind, pr PR) string {
	if k == Review {
		return string(Review)
	}
	head := pr.Head
	if head == "" {
		head = "?"
	}
	return string(k) + "@" + head
}

// Prune drops what was sent for problems pr no longer has, so the same problem coming back later is
// sent again; it reports whether r changed.
func (r *Record) Prune(pr PR) bool {
	now := problems(pr)
	keep := r.Sent[:0:0]
	for _, s := range r.Sent {
		kind, _, _ := strings.Cut(s, "@")
		if slices.Contains(now, Kind(kind)) {
			keep = append(keep, s)
		}
	}
	if len(keep) > 12 {
		keep = keep[len(keep)-12:]
	}
	changed := len(keep) != len(r.Sent)
	r.Sent = keep
	if len(now) == 0 && r.GaveUp {
		r.GaveUp, changed = false, true
	}
	return changed
}

// Next is what to do about pr, given what was sent for it. busy is whether its worker is working or
// waiting on someone: a prompt then would land mid-turn, so it waits for the worker to be at rest.
func Next(pr PR, r Record, busy bool) (Decision, bool) {
	if busy {
		return Decision{}, false
	}
	for _, k := range problems(pr) {
		kk := key(k, pr)
		if slices.Contains(r.Sent, kk) {
			continue
		}
		if r.Rounds >= MaxRounds {
			if r.GaveUp {
				return Decision{}, false
			}
			return Decision{GiveUp: true, Kind: k, Key: kk}, true
		}
		return Decision{Kind: k, Key: kk, Round: r.Rounds + 1}, true
	}
	return Decision{}, false
}

// Apply records d as done on r.
func (r *Record) Apply(d Decision, worker string) {
	r.Worker = worker
	if d.GiveUp {
		r.GaveUp = true
		return
	}
	r.Rounds = d.Round
	r.Sent = append(r.Sent, d.Key)
}

// Message is what the worker is told for d on pull request pr.
func Message(d Decision, pr PR) string {
	n, base := pr.Number, pr.Base
	if base == "" {
		base = "main"
	}
	var s string
	switch d.Kind {
	case CI:
		s = fmt.Sprintf("Checks are failing on your pull request #%d. Find the failing ones (`gh pr checks %d`, then `gh run view <run-id> --log-failed`), fix the cause on your branch, run what you can locally, commit and push. Don't skip, disable or loosen a test to get it green.", n, n)
	case Review:
		s = fmt.Sprintf("A reviewer asked for changes on your pull request #%d. Read the review (`gh pr view %d --comments`, and the line comments with `gh api repos/{owner}/{repo}/pulls/%d/comments`), address each point on your branch, commit and push. If you disagree with a point, say why here rather than leaving it.", n, n, n)
	case Conflict:
		s = fmt.Sprintf("Your pull request #%d has a merge conflict with %s. Merge the latest %s into your branch (`git fetch origin %s && git merge origin/%s`), resolve each conflict so both sides' changes survive, run the tests, commit and push. Don't rebase or force-push.", n, base, base, base, base)
	}
	return s + fmt.Sprintf(" (Round %d of %d.)", d.Round, MaxRounds)
}

// Why is d's problem in a few words, for a toast.
func Why(k Kind) string {
	switch k {
	case CI:
		return "failing checks"
	case Review:
		return "changes requested"
	case Conflict:
		return "a merge conflict"
	}
	return string(k)
}

// Store keeps the records of one floor, in pr-loop.json in its data.
type Store struct {
	mu   sync.Mutex
	path string
	recs map[int]Record
}

// Open reads dataDir's records; none when the file is missing or unreadable.
func Open(dataDir string) *Store {
	s := &Store{path: filepath.Join(dataDir, "pr-loop.json"), recs: map[int]Record{}}
	if b, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(b, &s.recs)
		if s.recs == nil {
			s.recs = map[int]Record{}
		}
	}
	return s
}

// Get is pull request n's record.
func (s *Store) Get(n int) Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.recs[n]
	r.Sent = slices.Clone(r.Sent)
	return r
}

// Put stores n's record, or drops it when it holds nothing.
func (s *Store) Put(n int, r Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Rounds == 0 && len(r.Sent) == 0 && !r.GaveUp {
		delete(s.recs, n)
	} else {
		s.recs[n] = r
	}
	s.save()
}

// Forget drops the records of pull requests that are done (merged or closed).
func (s *Store) Forget(done []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, n := range done {
		if _, ok := s.recs[n]; ok {
			delete(s.recs, n)
			changed = true
		}
	}
	if changed {
		s.save()
	}
}

func (s *Store) save() {
	if s.path == "" {
		return
	}
	b, err := json.MarshalIndent(s.recs, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, s.path)
	}
}
