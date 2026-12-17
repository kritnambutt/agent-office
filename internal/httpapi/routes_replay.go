package httpapi

// Replaying what a worker did, off its floor's event log (internal/events): which workers have a
// log, a stretch of one log, and the log as it's written. New in the Go office: the Node one keeps
// no event log, so it answers none of these.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/events"
)

// Journal is one open floor's event log, as the live office hands it to the routes.
type Journal struct {
	Floor string
	Name  string
	Store *events.Store
	// Live names the floor's workers at work now, by id.
	Live map[string]string
	// Savings is the floor's savings log (internal/savings), "" for none.
	Savings string
}

// ReplayFloor is a floor in the list of logs: the workers with one, the latest first.
type ReplayFloor struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Workers []ReplayWorker `json:"workers"`
}

// ReplayWorker is a worker with a log.
type ReplayWorker struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider,omitempty"`
	// Live: still at work (not sent home).
	Live bool `json:"live"`
	// Since is its first event, Last when its log was last written to (ms).
	Since int64 `json:"since,omitempty"`
	Last  int64 `json:"last"`
	Bytes int64 `json:"bytes"`
}

const (
	// maxListed is the most workers listed for one floor.
	maxListed = 200
	// pageSize is how many events a read gives without a limit, maxPage the most it gives.
	pageSize = 1000
	maxPage  = 5000
	// pingEvery keeps a stream's connection open through proxies while nothing happens.
	pingEvery = 20 * time.Second
)

// replayRoute is GET /api/replay (the floors' workers with a log), /api/replay/<floor>/<worker>
// (a page of its log: after=<seq>, since=<ms>, until=<ms>, limit) and
// /api/replay/<floor>/<worker>/stream (its log from after=<seq> on, then each event as it's
// written, as server-sent events).
var replayRoute = Route{Method: "GET", Prefix: "/api/replay", Handle: func(o *Office, r *Request) {
	rest := strings.TrimPrefix(r.Path, "/api/replay")
	if rest == "" || rest == "/" {
		Send(r.W, 200, map[string][]ReplayFloor{"floors": o.replayFloors()})
		return
	}
	parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(parts) < 2 || len(parts) > 3 || (len(parts) == 3 && parts[2] != "stream") {
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	store := o.journal(parts[0])
	if store == nil || !store.Has(parts[1]) {
		Send(r.W, 404, map[string]string{"error": "No log for that worker"})
		return
	}
	q := r.URL.Query()
	after := num(q.Get("after"))
	if len(parts) == 3 {
		// A browser's EventSource carries on where it got to when it reconnects.
		if id := num(r.R.Header.Get("Last-Event-ID")); id > after {
			after = id
		}
		o.stream(r, store, parts[1], after)
		return
	}
	limit := int(num(q.Get("limit")))
	if limit <= 0 {
		limit = pageSize
	}
	limit = min(limit, maxPage)
	page, err := store.Read(parts[1], after, num(q.Get("since")), num(q.Get("until")), limit)
	if err != nil {
		Send(r.W, 404, map[string]string{"error": "No log for that worker"})
		return
	}
	Send(r.W, 200, page)
}}

// num is a query's whole number, 0 when it isn't one.
func num(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (o *Office) journals() []Journal {
	if o.Journals == nil {
		return nil
	}
	return o.Journals()
}

// journal is a floor's event log, by the floor's id.
func (o *Office) journal(floor string) *events.Store {
	for _, j := range o.journals() {
		if j.Floor == floor {
			return j.Store
		}
	}
	return nil
}

// replayFloors is every open floor with the workers that have a log on it.
func (o *Office) replayFloors() []ReplayFloor {
	out := []ReplayFloor{}
	for _, j := range o.journals() {
		f := ReplayFloor{ID: j.Floor, Name: j.Name, Workers: []ReplayWorker{}}
		if j.Store != nil {
			for _, l := range j.Store.List() {
				if len(f.Workers) == maxListed {
					break
				}
				w := ReplayWorker{ID: l.Worker, Last: l.Last, Bytes: l.Bytes}
				// Its first event is its hire, which has its name and provider.
				if first, err := j.Store.Read(l.Worker, 0, 0, 0, 1); err == nil && len(first.Events) == 1 {
					e := first.Events[0]
					w.Name, w.Provider, w.Since = e.Name, e.Provider, e.At
				}
				if name, ok := j.Live[l.Worker]; ok {
					w.Live = true
					w.Name = name
				}
				if w.Name == "" {
					w.Name = l.Worker
				}
				f.Workers = append(f.Workers, w)
			}
		}
		out = append(out, f)
	}
	return out
}

// stream sends worker's log from after on, then each event as it's written, until the browser
// goes or the office closes.
func (o *Office) stream(r *Request, store *events.Store, worker string, after int64) {
	h := r.W.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	// So a proxy (nginx) passes each event on as it comes.
	h.Set("X-Accel-Buffering", "no")
	r.W.WriteHeader(http.StatusOK)
	flush := func() {
		if f, ok := r.W.(http.Flusher); ok {
			f.Flush()
		}
	}
	flush()
	ctx, cancel := context.WithCancel(r.R.Context())
	defer cancel()
	stop := context.AfterFunc(o.closing(), cancel)
	defer stop()
	for {
		page, err := store.Read(worker, after, 0, 0, pageSize)
		if err != nil {
			return
		}
		for _, e := range page.Events {
			b, err := json.Marshal(e)
			if err != nil {
				continue
			}
			// JSON has no newlines in it, so each event is one data line.
			if _, err := fmt.Fprintf(r.W, "id: %d\ndata: %s\n\n", e.Seq, b); err != nil {
				return
			}
			after = e.Seq
		}
		flush()
		if page.More {
			continue
		}
		wait, done := context.WithTimeout(ctx, pingEvery)
		got := store.Wait(wait, worker, after)
		done()
		if ctx.Err() != nil {
			return
		}
		if !got {
			if _, err := fmt.Fprint(r.W, ": ping\n\n"); err != nil {
				return
			}
			flush()
		}
	}
}
