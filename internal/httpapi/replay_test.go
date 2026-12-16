package httpapi

import (
	"bufio"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/events"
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
