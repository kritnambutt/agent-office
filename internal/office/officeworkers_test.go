package office

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// How the Node office reads the /office/workers requests, finds a worker and shows one, recorded by
// scripts/go-office-routes-vectors.ts.
type routeVectors struct {
	Hires []struct {
		Body   any
		Result any
	}
	Homes []struct {
		Body   any
		Result any
	}
	Workers []protocol.WorkerInfo
	Finds   []struct {
		Key    string
		All    bool
		Result string
	}
	Pulls  []protocol.GhPull
	Tasks  []protocol.QueueTask
	Rows   []json.RawMessage
	PrAsks []struct {
		Body   map[string]any
		Result any
	}
}

func loadRoutes(t *testing.T) routeVectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/officeworkers.json")
	if err != nil {
		t.Fatal(err)
	}
	var v routeVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestReadRequestsLikeNode(t *testing.T) {
	v := loadRoutes(t)
	providers := []protocol.AgentProvider{"claude", "codex", "opencode"}
	for _, c := range v.Hires {
		b, _ := c.Body.(map[string]any)
		ask, wrong := readHireRequest(b, providers)
		var got any = wrong
		if wrong == "" {
			m := map[string]any{"prompt": ask.prompt}
			if ask.provider != "" {
				m["provider"] = ask.provider
			}
			if ask.model != nil {
				m["model"] = *ask.model
			}
			if ask.effort != "" {
				m["effort"] = string(ask.effort)
			}
			if ask.worktree != nil {
				m["worktree"] = *ask.worktree
			}
			if ask.desk != "" {
				m["desk"] = ask.desk
			}
			if ask.issue > 0 {
				m["issue"] = float64(ask.issue)
			}
			got = m
		}
		if !reflect.DeepEqual(got, c.Result) {
			t.Errorf("hire %.80v:\n got %v\nwant %v", c.Body, got, c.Result)
		}
	}
	for _, c := range v.Homes {
		b, _ := c.Body.(map[string]any)
		ask, wrong := readHomeRequest(b)
		var got any = wrong
		if wrong == "" {
			workers := []any{}
			for _, w := range ask.workers {
				workers = append(workers, w)
			}
			m := map[string]any{"workers": workers, "merged": ask.merged}
			if ask.cleanup != "" {
				m["cleanup"] = ask.cleanup
			}
			got = m
		}
		if !reflect.DeepEqual(got, c.Result) {
			t.Errorf("home %.80v:\n got %v\nwant %v", c.Body, got, c.Result)
		}
	}
}

func TestWorkersLikeNode(t *testing.T) {
	v := loadRoutes(t)
	for _, c := range v.Finds {
		list := v.Workers
		if !c.All {
			list = nil
		}
		w, wrong := findWorker(list, c.Key)
		got := wrong
		if wrong == "" {
			got = w.Id
		}
		if got != c.Result {
			t.Errorf("find %q: got %q, want %q", c.Key, got, c.Result)
		}
	}
	for i, w := range v.Workers {
		var want bytes.Buffer
		_ = json.Compact(&want, v.Rows[i])
		if got := encode(rowOf(w, pullsView{v.Pulls, v.Tasks}, "w-3")); string(got) != want.String() {
			t.Errorf("row %s:\n got %s\nwant %s", w.Id, got, want.String())
		}
	}
	for _, c := range v.PrAsks {
		ask, wrong := readPrRequest(c.Body)
		var got any = wrong
		if wrong == "" {
			m := map[string]any{}
			if ask.worker != "" {
				m["worker"] = ask.worker
			}
			if ask.pr > 0 {
				m["pr"] = float64(ask.pr)
			}
			if ask.repo != "" {
				m["repo"] = ask.repo
			}
			got = m
		}
		if !reflect.DeepEqual(got, c.Result) {
			t.Errorf("pr %v: got %v, want %v", c.Body, got, c.Result)
		}
	}
}
