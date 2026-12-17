package httpapi

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
	"github.com/kritnambutt/agent-office/internal/events"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/savings"
)

// A floor's logs are listed, read a page at a time, and followed as they're written.
func TestReplayReadsTheEventLog(t *testing.T) {
	o, srv := office(t)
	store := events.Open(filepath.Join(t.TempDir(), "events"))
	o.Journals = func() []Journal {
		return []Journal{{Floor: "main", Name: "agent-office", Store: store, Live: map[string]string{"w-2": "Grace"}}}
	}
	store.Append(events.Event{Worker: "w-1", Kind: events.Hire, Name: "Ada", Provider: "codex", At: 1000})
	for i := 2; i <= 7; i++ {
		store.Append(events.Event{Worker: "w-1", Kind: events.ToolStart, Tool: "Bash", At: int64(1000 * i)})
	}
	store.Append(events.Event{Worker: "w-2", Kind: events.Hire, Name: "Grace (old name)", Provider: "claude", At: 9000})

	c := newClient(t, srv)
	if res, _ := c.do("GET", "/api/replay", ""); res.StatusCode != 401 {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)

	var list struct{ Floors []ReplayFloor }
	res, body := c.do("GET", "/api/replay", "")
	if err := json.Unmarshal([]byte(body), &list); err != nil || res.StatusCode != 200 || len(list.Floors) != 1 {
		t.Fatalf("list: %d %s", res.StatusCode, body)
	}
	ws := list.Floors[0].Workers
	byID := map[string]ReplayWorker{}
	for _, w := range ws {
		byID[w.ID] = w
	}
	if len(ws) != 2 || byID["w-1"].Name != "Ada" || byID["w-1"].Live || byID["w-1"].Provider != "codex" || byID["w-1"].Since != 1000 ||
		byID["w-2"].Name != "Grace" || !byID["w-2"].Live {
		t.Fatalf("workers %+v", ws)
	}

	// A page at a time: after the last seq read, until there are no more.
	var seen []int64
	after := int64(0)
	for range 10 {
		var page events.Page
		_, body := c.do("GET", "/api/replay/main/w-1?limit=3&after="+itoa(after), "")
		if err := json.Unmarshal([]byte(body), &page); err != nil {
			t.Fatal(body)
		}
		for _, e := range page.Events {
			seen = append(seen, e.Seq)
			after = e.Seq
		}
		if !page.More {
			break
		}
	}
	if len(seen) != 7 || seen[0] != 1 || seen[6] != 7 {
		t.Fatalf("paged through %v", seen)
	}
	var between events.Page
	_, body = c.do("GET", "/api/replay/main/w-1?since=3000&until=5000", "")
	if json.Unmarshal([]byte(body), &between); len(between.Events) != 2 || between.Events[0].At != 3000 {
		t.Fatalf("between: %s", body)
	}
	for _, path := range []string{"/api/replay/main/w-9", "/api/replay/attic/w-1", "/api/replay/main", "/api/replay/main/w-1/x", "/api/replay/main/..%2Fw-1"} {
		if res, _ := c.do("GET", path, ""); res.StatusCode != 404 {
			t.Errorf("%s: %d", path, res.StatusCode)
		}
	}

	// The stream: what's there after the seq it's asked for, then each event as it comes.
	req, _ := http.NewRequest("GET", srv.URL+"/api/replay/main/w-1/stream?after=5", nil)
	req.Header.Set("Last-Event-ID", "6")
	sres, err := c.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer sres.Body.Close()
	if ct := sres.Header.Get("Content-Type"); sres.StatusCode != 200 || ct != "text/event-stream" {
		t.Fatalf("stream: %d %s", sres.StatusCode, ct)
	}
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(sres.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	next := func() events.Event {
		t.Helper()
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatal("stream ended")
				}
				if d, ok := strings.CutPrefix(l, "data: "); ok {
					var e events.Event
					if err := json.Unmarshal([]byte(d), &e); err != nil {
						t.Fatal(err)
					}
					return e
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no event")
			}
		}
	}
	if e := next(); e.Seq != 7 {
		t.Fatalf("first streamed %+v", e)
	}
	store.Append(events.Event{Worker: "w-1", Kind: events.TurnEnd})
	if e := next(); e.Seq != 8 || e.Kind != events.TurnEnd {
		t.Fatalf("live %+v", e)
	}
	// Closing the office ends the stream.
	o.Close()
	select {
	case _, ok := <-lines:
		for ok {
			_, ok = <-lines
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream outlived the office")
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// What each worker spent per model, over a stretch, beside the ledger's days.
func TestSpendAddsUpTheLog(t *testing.T) {
	o, srv := office(t)
	store := events.Open(filepath.Join(t.TempDir(), "events"))
	o.Journals = func() []Journal {
		return []Journal{{Floor: "main", Name: "app", Store: store, Live: map[string]string{"w-2": "Grace"}}}
	}
	o.Ledger = func() LedgerView {
		return LedgerView{State: protocol.UsageState{Day: "2026-12-16", Total: protocol.Usage{Cost: 9}}, Days: map[string]protocol.Usage{"2026-12-16": {Cost: 2}, "2026-12-14": {Cost: 7}}}
	}
	model := func(s string) *string { return &s }
	store.Append(events.Event{Worker: "w-1", Kind: events.Hire, Name: "Ada", Provider: "claude", At: 1000})
	store.Append(events.Event{Worker: "w-1", Kind: events.Usage, At: 2000, Usage: &protocol.Usage{Input: 100, Output: 10, Cost: 1, Calls: 1, Model: model("opus")}})
	store.Append(events.Event{Worker: "w-1", Kind: events.Usage, At: 5000, Usage: &protocol.Usage{Input: 50, Cost: 0.25, Calls: 1, Model: model("haiku")}})
	store.Append(events.Event{Worker: "w-2", Kind: events.Hire, Name: "G", Provider: "codex", At: 1000})
	store.Append(events.Event{Worker: "w-2", Kind: events.Usage, At: 3000, Usage: &protocol.Usage{Input: 400, Cost: 2, Calls: 2, Model: model("gpt")}})
	store.Append(events.Event{Worker: "w-3", Kind: events.Hire, Name: "Idle", At: 1000})

	c := newClient(t, srv)
	if res, _ := c.do("GET", "/api/spend", ""); res.StatusCode != 401 {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)
	var all Spend
	_, body := c.do("GET", "/api/spend", "")
	if err := json.Unmarshal([]byte(body), &all); err != nil {
		t.Fatal(body)
	}
	if len(all.Workers) != 2 || all.Workers[0].ID != "w-2" || all.Workers[0].Name != "Grace" || !all.Workers[0].Live ||
		all.Workers[1].Name != "Ada" || all.Workers[1].Total.Cost != 1.25 || len(all.Workers[1].Models) != 2 || all.Workers[1].FloorName != "app" {
		t.Fatalf("workers %s", body)
	}
	if all.Total.Cost != 3.25 || all.Total.Input != 550 || len(all.Models) != 3 || all.Models[0].Model != "gpt" {
		t.Fatalf("totals %s", body)
	}
	if all.Ledger == nil || all.Ledger.Total.Cost != 9 || len(all.Ledger.Days) != 2 || all.Ledger.Days[0].Day != "2026-12-14" || all.Ledger.Days[1].Cost != 2 {
		t.Fatalf("ledger %s", body)
	}
	var some Spend
	_, body = c.do("GET", "/api/spend?since=1500&until=4000", "")
	json.Unmarshal([]byte(body), &some)
	if len(some.Workers) != 2 || some.Total.Cost != 3 || some.Since != 1500 || some.Until != 4000 {
		t.Fatalf("between %s", body)
	}
}

// Antigravity's swarms, read off its files under the home folder.
func TestAgySwarmsAreListedAndRead(t *testing.T) {
	o, srv := office(t)
	home := t.TempDir()
	o.Swarms = agyswarm.New(home)
	id := "11111111-2222-3333-4444-555555555555"
	dir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", id, ".system_generated", "swarm")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "members.json"), []byte(`{"title":"T","members":{"coordinator":{"role":"coordinator","phase":"RUNNING"}}}`), 0o600)
	os.WriteFile(filepath.Join(dir, "board.jsonl"), []byte(`{"seq":1,"agent":"coordinator","text":"hi @w","time":"2026-12-09 22:52:44"}`+"\n"+`{"seq":2,"agent":"w","text":"ok","time":"2026-12-09 22:53:00"}`+"\n"), 0o600)
	c := newClient(t, srv)
	if res, _ := c.do("GET", "/api/agy-swarms", ""); res.StatusCode != 401 {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)
	var list struct{ Swarms []agyswarm.Swarm }
	_, body := c.do("GET", "/api/agy-swarms", "")
	if json.Unmarshal([]byte(body), &list); len(list.Swarms) != 1 || list.Swarms[0].ID != id || list.Swarms[0].App != "antigravity-cli" || list.Swarms[0].Posts != 2 {
		t.Fatalf("list %s", body)
	}
	var b agyswarm.Board
	_, body = c.do("GET", "/api/agy-swarms/"+id+"?after=1", "")
	if json.Unmarshal([]byte(body), &b); len(b.Posts) != 1 || b.Posts[0].Agent != "w" || b.Swarm.Title != "T" || len(b.Swarm.Members) != 1 {
		t.Fatalf("board %s", body)
	}
	for _, path := range []string{"/api/agy-swarms/nope", "/api/agy-swarms/" + id + "/x", "/api/agy-swarms/..%2F" + id} {
		if res, _ := c.do("GET", path, ""); res.StatusCode != 404 {
			t.Errorf("%s: %d", path, res.StatusCode)
		}
	}
}

// The spend route's routes and savings: per CLI, cache reads included, and what squeeze and the code
// tools spared, with the shell commands that slipped through.
func TestSpendSplitsRoutesAndShowsWhatWasSaved(t *testing.T) {
	o, srv := office(t)
	dir := t.TempDir()
	store := events.Open(filepath.Join(dir, "events"))
	log := filepath.Join(dir, savings.File)
	o.Journals = func() []Journal {
		return []Journal{{Floor: "main", Name: "app", Store: store, Live: map[string]string{}, Savings: log}}
	}
	model := func(s string) *string { return &s }
	store.Append(events.Event{Worker: "w-1", Kind: events.Hire, Name: "Ada", Provider: "claude", At: 1000})
	store.Append(events.Event{Worker: "w-1", Kind: events.Usage, At: 2000, Usage: &protocol.Usage{Input: 100, CacheRead: 900, Cost: 1, Calls: 1, Model: model("opus")}})
	store.Append(events.Event{Worker: "w-2", Kind: events.Hire, Name: "Bo", Provider: "claude", At: 1000})
	store.Append(events.Event{Worker: "w-2", Kind: events.Usage, At: 2000, Usage: &protocol.Usage{Input: 10, CacheRead: 90, Cost: 0.5, Calls: 1, Model: model("opus")}})
	store.Append(events.Event{Worker: "w-3", Kind: events.Hire, Name: "Cy", Provider: "codex", At: 1000})
	store.Append(events.Event{Worker: "w-3", Kind: events.Usage, At: 2000, Usage: &protocol.Usage{Input: 400, Cost: 2, Calls: 2, Model: model("gpt")}})
	// Ada ran pnpm test uncut twice, and git status squeezed once.
	for i, call := range []string{"a", "b"} {
		store.Append(events.Event{Worker: "w-1", Kind: events.ToolStart, Tool: "Bash", Call: call, Args: json.RawMessage(`{"command":"CI=1 pnpm test --silent"}`), At: int64(3000 + i)})
		store.Append(events.Event{Worker: "w-1", Kind: events.ToolEnd, Tool: "Bash", Call: call, Out: 8000, At: int64(3100 + i)})
	}
	store.Append(events.Event{Worker: "w-1", Kind: events.ToolStart, Tool: "Bash", Call: "c", Args: json.RawMessage(`{"command":"git status"}`), At: 3200})
	store.Append(events.Event{Worker: "w-1", Kind: events.Guard, Tool: "Bash", Call: "c", Status: "squeeze", Rule: "squeeze", At: 3201})
	store.Append(events.Event{Worker: "w-1", Kind: events.ToolEnd, Tool: "Bash", Call: "c", Out: 9000, At: 3300})
	savings.Append(log, savings.Entry{At: 3250, Worker: "w-1", By: savings.Squeeze, What: "git status", Raw: 9000, Kept: 1000})
	savings.Append(log, savings.Entry{At: 3400, Worker: "w-2", By: savings.Code, What: "outline", Raw: 4400, Kept: 400})
	savings.Append(log, savings.Entry{At: 9000, Worker: "w-2", By: savings.Code, What: "outline", Raw: 400, Kept: 0})

	c := newClient(t, srv)
	c.do("POST", "/api/login", `{"password":"hunter2"}`)
	var all Spend
	_, body := c.do("GET", "/api/spend?until=5000", "")
	if err := json.Unmarshal([]byte(body), &all); err != nil {
		t.Fatal(body)
	}
	if len(all.Routes) != 2 || all.Routes[0].Route != "codex" || all.Routes[1].Route != "claude" || all.Routes[1].Workers != 2 ||
		all.Routes[1].Total.CacheRead != 990 || all.Routes[1].Total.Tokens() != 1100 || all.Routes[1].Total.Cost != 1.5 {
		t.Fatalf("routes %s", body)
	}
	s := all.Saved
	if s.Runs != 2 || s.Saved != 3000 || len(s.By) != 2 || s.By[0].Key != savings.Squeeze || s.By[0].Saved != 2000 || s.By[1].Saved != 1000 {
		t.Fatalf("saved %s", body)
	}
	if len(s.Workers) != 2 || s.Workers[0].Name != "Ada" || s.Workers[1].Name != "Bo" || len(s.Commands) != 2 || s.Commands[0].Key != "git status" || s.Commands[1].By != savings.Code {
		t.Fatalf("saved per worker and command %s", body)
	}
	if len(s.Slipped) != 1 || s.Slipped[0].Command != "pnpm test" || s.Slipped[0].Runs != 2 || s.Slipped[0].Out != 16000 || s.Slipped[0].Tokens != 4000 {
		t.Fatalf("slipped %s", body)
	}
}
