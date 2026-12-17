package github

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

type rule struct {
	Has []string `json:"has"`
	Out *string  `json:"out"`
	Err *string  `json:"err"`
}

type vectors struct {
	Rules     []rule          `json:"rules"`
	Boards    json.RawMessage `json:"boards"`
	Pull      json.RawMessage `json:"pull"`
	PullAsMe  json.RawMessage `json:"pullAsMe"`
	Issue     json.RawMessage `json:"issue"`
	Labels    json.RawMessage `json:"labels"`
	Commented json.RawMessage `json:"commented"`
	Refused   json.RawMessage `json:"refused"`
	Labeled   json.RawMessage `json:"labeled"`
	Unlabeled json.RawMessage `json:"unlabeled"`
	OnlyRead  json.RawMessage `json:"onlyRead"`
	Friendly  []struct {
		Raw string `json:"raw"`
		Out string `json:"out"`
	} `json:"friendly"`
}

func load(t *testing.T) vectors {
	t.Helper()
	b, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// fake answers as the vectors script's fake gh does: by the first rule whose words are all in the arguments.
func fake(rules []rule) (Runner, *[][]string) {
	var mu sync.Mutex
	calls := &[][]string{}
	return func(args []string, dir string, timeout time.Duration, env []string) (string, error) {
		mu.Lock()
		*calls = append(*calls, args)
		mu.Unlock()
		for _, r := range rules {
			if !all(r.Has, args) {
				continue
			}
			if r.Err != nil {
				return "", errors.New(FriendlyError(*r.Err))
			}
			return *r.Out, nil
		}
		return "", errors.New("no rule for gh " + strings.Join(args, " "))
	}, calls
}

func all(words, args []string) bool {
	for _, w := range words {
		if !slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, w) }) {
			return false
		}
	}
	return true
}

// same compares as JSON values, so key order doesn't matter.
func same(t *testing.T, what string, want json.RawMessage, got any) {
	t.Helper()
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var w, g any
	_ = json.Unmarshal(want, &w)
	_ = json.Unmarshal(b, &g)
	if !reflect.DeepEqual(w, g) {
		t.Errorf("%s:\n got  %s\n want %s", what, b, want)
	}
}

type result struct {
	Comment *protocol.GhComment `json:"comment,omitzero"`
	Labels  []protocol.GhLabel  `json:"labels,omitzero"`
	Error   string              `json:"error,omitzero"`
}

func TestMatchesNode(t *testing.T) {
	v := load(t)
	run, _ := fake(v.Rules)
	g := New("/repo", run, nil, nil)
	defer g.Stop()
	g.Refresh()
	is, ps := g.Issues(), g.Pulls()
	is.FetchedAt, ps.FetchedAt = 0, 0
	same(t, "boards", v.Boards, map[string]any{"issues": is, "pulls": ps})

	pull, err := g.PullDetail(10, "")
	if err != nil {
		t.Fatal(err)
	}
	same(t, "pull", v.Pull, pull)
	pull, _ = g.PullDetail(10, "ada")
	same(t, "pull as me", v.PullAsMe, pull)
	issue, err := g.IssueDetail(1, "")
	if err != nil {
		t.Fatal(err)
	}
	same(t, "issue", v.Issue, issue)
	labels, err := g.RepoLabels()
	if err != nil {
		t.Fatal(err)
	}
	same(t, "labels", v.Labels, labels)

	c, e := g.Comment("issue", 1, "hi", nil)
	same(t, "commented", v.Commented, result{Comment: c, Error: e})
	c, e = g.Comment("issue", 2, "hi", nil)
	same(t, "refused", v.Refused, result{Comment: c, Error: e})
	l, e := g.SetLabels("issue", 1, []string{"p1"}, []string{"gone"}, nil)
	same(t, "labeled", v.Labeled, map[string]any{"labels": l})
	l, e = g.SetLabels("pull", 10, nil, []string{"feat x"}, nil)
	if e != "" {
		t.Fatal(e)
	}
	same(t, "unlabeled", v.Unlabeled, map[string]any{"labels": l})
	l, _ = g.SetLabels("issue", 3, nil, nil, nil)
	same(t, "only read", v.OnlyRead, map[string]any{"labels": l})

	for _, f := range v.Friendly {
		if got := FriendlyError(f.Raw); got != f.Out {
			t.Errorf("FriendlyError(%q) = %q, want %q", f.Raw, got, f.Out)
		}
	}
}

func TestLabelsShowAtOnceAndOutlastAStaleList(t *testing.T) {
	v := load(t)
	run, _ := fake(v.Rules)
	var mu sync.Mutex
	var sent []Issues
	g := New("/repo", run, func(s Issues) { mu.Lock(); sent = append(sent, s); mu.Unlock() }, nil)
	clock := time.UnixMilli(1000)
	g.now = func() time.Time { return clock }
	g.Refresh()
	clock = time.UnixMilli(2000)
	g.SetLabels("issue", 1, []string{"p1"}, nil, nil)
	g.Stop()
	mu.Lock()
	defer mu.Unlock()
	last := sent[len(sent)-1]
	var names []string
	for _, l := range last.Items[0].Labels {
		names = append(names, l.Name)
	}
	if !slices.Contains(names, "p1") {
		t.Fatalf("the board doesn't show the new label: %v", names)
	}
	// A list asked for before the change still has the old labels: the new ones stay over it.
	g.mu.Lock()
	items := relabelItems(g, "issue", []protocol.GhIssue{{Number: 1}}, 1500, func(i *protocol.GhIssue) (float64, *[]protocol.GhLabel) { return i.Number, &i.Labels })
	g.mu.Unlock()
	if len(items[0].Labels) != 2 {
		t.Fatalf("a stale list wins over the new labels: %v", items[0].Labels)
	}
}

func TestClaimsAndMergeWatch(t *testing.T) {
	c := NewClaims()
	answered := c.Take(7)
	issue := func(n float64, who ...string) protocol.GhIssue { return protocol.GhIssue{Number: n, Assignees: who} }
	taken := func(is []protocol.GhIssue) (out []float64) {
		for _, i := range is {
			if i.Taken != nil {
				out = append(out, i.Number)
			}
		}
		return
	}
	if got := taken(c.Mark([]protocol.GhIssue{issue(6), issue(7)}, 0)); !slices.Equal(got, []float64{7}) {
		t.Fatalf("taken %v", got)
	}
	answered(true, 2000)
	if got := taken(c.Mark([]protocol.GhIssue{issue(7)}, 1500)); !slices.Equal(got, []float64{7}) {
		t.Fatalf("a list asked before it was assigned unmarked it: %v", got)
	}
	if got := taken(c.Mark([]protocol.GhIssue{issue(7, "octocat")}, 2500)); got != nil || c.Has(7) {
		t.Fatalf("a list asked after it was assigned should be believed: %v", got)
	}
	back := c.Take(8)
	back(false, 0)
	if c.Has(8) {
		t.Fatal("an issue GitHub wouldn't assign stays taken")
	}

	pull := func(n float64, state string) protocol.GhPull { return protocol.GhPull{Number: n, State: state} }
	w := NewMergeWatch()
	if m := w.Look([]protocol.GhPull{pull(1, "OPEN"), pull(2, "MERGED")}); len(m) != 0 {
		t.Fatal("the first look rang")
	}
	if !w.Ring(5) || w.Ring(5) {
		t.Fatal("Ring")
	}
	if m := w.Look([]protocol.GhPull{pull(1, "MERGED"), pull(2, "MERGED")}); len(m) != 1 || m[0].Number != 1 {
		t.Fatalf("merged %v", m)
	}
	if m := w.Look([]protocol.GhPull{pull(1, "MERGED")}); len(m) != 0 {
		t.Fatal("rang twice")
	}
}

func TestCut(t *testing.T) {
	if got := cut("ab😀c", 3); got != "ab" {
		t.Fatalf("cut split a character: %q", got)
	}
	if got := cut("ab😀c", 4); got != "ab😀" {
		t.Fatalf("cut %q", got)
	}
}
