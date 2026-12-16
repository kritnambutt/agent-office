package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// What the Node office makes of the same transcripts, prices and token counts, recorded by
// scripts/go-usage-vectors.ts.
type vectors struct {
	Prices []struct {
		Model string
		Price [3]float64
	}
	Messages []struct {
		Model  string
		Usage  any
		Result any
	}
	Scans []struct {
		File     string
		Text     string
		Truncate bool
		Changed  bool
		Tracker  any
		Usage    any
		Feed     []struct {
			Text string
			Kind string
			Ok   bool
			At   *float64
		}
	}
	Restores []struct {
		Saved   any
		Tracker any
		Usage   any
	}
	Hooks []struct {
		Line any
		Hook *struct {
			Text string
			Ok   bool
			At   *float64
		}
	}
	Codex []struct {
		Value any
		Usage any
	}
}

func load(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// asJSON is v as JSON.parse(JSON.stringify(v)) would have it, with dir written <dir>.
func asJSON(t *testing.T, v any, dir string) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if dir != "" {
		q, _ := json.Marshal(dir)
		b = []byte(strings.ReplaceAll(string(b), strings.Trim(string(q), `"`), "<dir>"))
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func TestPricesLikeNode(t *testing.T) {
	v := load(t)
	for _, c := range v.Prices {
		if got := PriceOf(c.Model); got != c.Price {
			t.Errorf("%q: %v, want %v", c.Model, got, c.Price)
		}
	}
	for _, c := range v.Messages {
		if got := asJSON(t, OfMessage(c.Model, c.Usage), ""); !reflect.DeepEqual(got, c.Result) {
			t.Errorf("%q %v:\n got %v\nwant %v", c.Model, c.Usage, got, c.Result)
		}
	}
}

func TestTranscriptsLikeNode(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "sess.jsonl")
	sub := filepath.Join(dir, "sess", "subagents", "agent-a.jsonl")
	_ = os.MkdirAll(filepath.Dir(sub), 0o700)
	_ = os.WriteFile(main, nil, 0o600)
	tr := NewTracker()
	tr.Transcript = main
	type fed struct {
		Text string
		Ok   bool
		At   *float64
	}
	var feed []fed
	for i, s := range load(t).Scans {
		switch {
		case s.Truncate:
			_ = os.WriteFile(main, nil, 0o600)
		default:
			file := main
			if s.File == "sub" {
				file = sub
			}
			f, _ := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			_, _ = f.WriteString(s.Text)
			_ = f.Close()
		}
		changed := tr.Scan(func(h Hook) { feed = append(feed, fed{h.Text, h.Ok, h.At}) })
		if changed != s.Changed {
			t.Errorf("step %d: changed %v, want %v", i, changed, s.Changed)
		}
		if got := asJSON(t, tr, dir); !reflect.DeepEqual(got, s.Tracker) {
			t.Errorf("step %d tracker:\n got %v\nwant %v", i, got, s.Tracker)
		}
		if got := asJSON(t, tr.Usage(), ""); !reflect.DeepEqual(got, s.Usage) {
			t.Errorf("step %d usage:\n got %v\nwant %v", i, got, s.Usage)
		}
		if len(feed) != len(s.Feed) {
			t.Fatalf("step %d feed: %v, want %v", i, feed, s.Feed)
		}
		for j, f := range s.Feed {
			if feed[j].Text != f.Text || feed[j].Ok != f.Ok || !reflect.DeepEqual(feed[j].At, f.At) {
				t.Errorf("step %d feed %d: %+v, want %+v", i, j, feed[j], f)
			}
		}
	}
}

func TestRestoreLikeNode(t *testing.T) {
	for _, c := range load(t).Restores {
		tr := Restore(c.Saved)
		if got := asJSON(t, tr, ""); !reflect.DeepEqual(got, c.Tracker) {
			t.Errorf("%v:\n got %v\nwant %v", c.Saved, got, c.Tracker)
		}
		if got := asJSON(t, tr.Usage(), ""); !reflect.DeepEqual(got, c.Usage) {
			t.Errorf("%v usage:\n got %v\nwant %v", c.Saved, got, c.Usage)
		}
	}
}

func TestHooksAndCodexLikeNode(t *testing.T) {
	v := load(t)
	for _, c := range v.Hooks {
		h, ok := HookFromTranscript(c.Line)
		if ok != (c.Hook != nil) || ok && (h.Text != c.Hook.Text || h.Ok != c.Hook.Ok || !reflect.DeepEqual(h.At, c.Hook.At)) {
			t.Errorf("%v: %+v %v, want %+v", c.Line, h, ok, c.Hook)
		}
	}
	for _, c := range v.Codex {
		var got any
		if u := CodexTokenUsage(c.Value); u != nil {
			got = asJSON(t, u, "")
		}
		if !reflect.DeepEqual(got, c.Usage) {
			t.Errorf("%v:\n got %v\nwant %v", c.Value, got, c.Usage)
		}
	}
}
