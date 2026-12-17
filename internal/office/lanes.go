package office

// What a floor's project needs to watch a team's board (internal/project/watch.go): what the office
// last saw of each worker, and a small model to sum the board up for the narrator.

import (
	"context"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
	teamboard "github.com/kritnambutt/agent-office/internal/board"
	"github.com/kritnambutt/agent-office/internal/project"
)

// seenOf is what f's office last saw of a worker: its status, and when its event log last grew
// (or when it was hired, before it has one).
func seenOf(f *Floor) func(id string) (teamboard.Seen, bool) {
	return func(id string) (teamboard.Seen, bool) {
		w, ok := f.workers.Get(id)
		if !ok {
			return teamboard.Seen{}, false
		}
		s := teamboard.Seen{Status: string(w.Status), Last: f.workers.Journal().LastWrite(id)}
		if s.Last.IsZero() {
			s.Last = time.UnixMilli(int64(w.CreatedAt))
		}
		return s, true
	}
}

// summarizeFor sums up a board's posts with the office's small model.
func summarizeFor(o *Office) func(ctx context.Context, goal string, posts []agyswarm.Post) (string, error) {
	return func(ctx context.Context, goal string, posts []agyswarm.Post) (string, error) {
		var out struct{ Summary string }
		schema := `{"type":"object","properties":{"summary":{"type":"string","maxLength":1200}},"required":["summary"],"additionalProperties":false}`
		if err := askerOf(o).Ask(ctx, project.SummarySystem, project.SummaryInput(goal, posts), schema, &out); err != nil {
			return "", err
		}
		return strings.TrimSpace(out.Summary), nil
	}
}
