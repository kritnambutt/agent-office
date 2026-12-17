package github

import (
	"math"
	"strings"
	"sync"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func trimSpace(s string) string { return strings.TrimSpace(s) }

func joinComma(s []string) string { return strings.Join(s, ",") }

// Claims are the issues workers just took. Assigning one on GitHub and listing the issues again
// takes seconds, so each is marked taken on the board from the moment it's handed over until a
// list has its assignee.
type Claims struct {
	mu      sync.Mutex
	claimed map[int]*claim
}

type claim struct{ at float64 }

func NewClaims() *Claims { return &Claims{claimed: map[int]*claim{}} }

// Take is a worker taking issue n. Call what it returns once GitHub has answered, with whether it's
// assigned now (and when, in ms).
func (c *Claims) Take(n int) func(assigned bool, now int64) {
	cl := &claim{at: math.Inf(1)}
	c.mu.Lock()
	c.claimed[n] = cl
	c.mu.Unlock()
	return func(assigned bool, now int64) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if assigned {
			cl.at = float64(now)
		} else if c.claimed[n] == cl {
			// Unless someone handed it over again meanwhile, and GitHub hasn't answered them yet.
			delete(c.claimed, n)
		}
	}
}

func (c *Claims) Has(n int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.claimed[n] != nil
}

// Mark is items with the taken ones marked. A list asked for (asked, ms) before an issue was
// assigned doesn't have its assignee yet, so it stays marked over it; one asked for after is
// believed, and the claim forgotten.
func (c *Claims) Mark(items []protocol.GhIssue, asked int64) []protocol.GhIssue {
	c.mu.Lock()
	defer c.mu.Unlock()
	for n, cl := range c.claimed {
		if cl.at < float64(asked) {
			delete(c.claimed, n)
		}
	}
	out := make([]protocol.GhIssue, len(items))
	for i, it := range items {
		it.Taken = nil
		if c.claimed[int(it.Number)] != nil {
			it.Taken = ptr(true)
		}
		out[i] = it
	}
	return out
}

// MergeWatch spots pull requests that merged between two looks at the list, so the gong rings
// however they merged: from the PR window, by a worker's gh pr merge, by auto-merge, or on GitHub.
type MergeWatch struct {
	mu sync.Mutex
	// Open at the last look; nil until the first, so starting the office up rings for nothing.
	open map[float64]bool
	// Rang for already (merged from the PR window), so the next look doesn't ring them again.
	rang map[float64]bool
}

func NewMergeWatch() *MergeWatch { return &MergeWatch{rang: map[float64]bool{}} }

// Ring is the gong ringing for n: false if it already has.
func (w *MergeWatch) Ring(n float64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.rang[n] {
		return false
	}
	w.rang[n] = true
	return true
}

// Look takes a fresh list from GitHub: the pull requests that merged since the last look and
// haven't rung yet.
func (w *MergeWatch) Look(pulls []protocol.GhPull) []protocol.GhPull {
	w.mu.Lock()
	defer w.mu.Unlock()
	var merged []protocol.GhPull
	if w.open != nil {
		for _, p := range pulls {
			if p.State == "MERGED" && w.open[p.Number] && !w.rang[p.Number] {
				merged = append(merged, p)
			}
		}
	}
	// Once GitHub says it merged, it never shows as open again to ring twice.
	for _, p := range pulls {
		if p.State == "MERGED" {
			delete(w.rang, p.Number)
		}
	}
	w.open = map[float64]bool{}
	for _, p := range pulls {
		if p.State == "OPEN" {
			w.open[p.Number] = true
		}
	}
	return merged
}
