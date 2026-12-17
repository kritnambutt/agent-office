package project

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
	"github.com/kritnambutt/agent-office/internal/board"
	"github.com/kritnambutt/agent-office/internal/worktrees"
)

func TestLanesMonitorAndNarratorOnATeamsBoard(t *testing.T) {
	dir := t.TempDir()
	fl := &floor{w: &fakeWorkers{capacity: 10, trees: worktrees.New(dir, dir)}}
	clock := time.Unix(50_000, 0)
	opts := fl.options(dir, true)
	opts.Boards = filepath.Join(dir, "swarms")
	opts.Watch = -1
	opts.Now = func() time.Time { return clock }
	hired := clock
	opts.Seen = func(id string) (board.Seen, bool) { return board.Seen{Status: "working", Last: hired}, true }
	summaries := 0
	opts.Summarize = func(_ context.Context, goal string, posts []agyswarm.Post) (string, error) {
		summaries++
		return "Worker 1 is planning.", nil
	}
	fl.p = Open(opts)
	defer fl.p.Close()
	fl.p.Start(read(t, request("team")), "Yo", "", "")
	fl.settle()
	if !fl.p.Look() {
		t.Fatal("a running team is watched")
	}
	if l := fl.p.Run().Roles[0].Lane; l == nil || *l != "working" {
		t.Fatalf("lane: %v", l)
	}
	clock = clock.Add(12 * time.Minute)
	fl.p.Look()
	if l := fl.p.Run().Roles[0].Lane; *l != "quiet" {
		t.Fatalf("quiet: %v", *l)
	}
	if p := fl.w.prompts; len(p) != 1 || !strings.HasPrefix(p[0], "1: You've been quiet for 12 minutes") {
		t.Fatalf("nudged: %v", p)
	}
	bd, _ := fl.p.Board("1")
	for range 8 {
		bd.Post("Worker 1", "", "step")
	}
	fl.p.Look()
	if summaries != 1 {
		t.Fatalf("narrated: %d", summaries)
	}
	if !strings.Contains(fl.w.list()[0].Prompt, NarratorNote) {
		t.Fatal("the brief says what the narrator's posts are")
	}
	fl.p.Stop()
	if fl.p.Look() {
		t.Fatal("a stopped run isn't watched")
	}
}
