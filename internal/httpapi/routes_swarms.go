package httpapi

// The swarms Antigravity runs on this machine, read off its own files (internal/agyswarm) and
// shown as they are: the office takes no part in them. New in the Go office.

import (
	"strings"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
)

// agySwarmsRoute is GET /api/agy-swarms (every swarm found, the latest first) and
// /api/agy-swarms/<id>?after=<seq>&limit=<n> (one, whole, and a page of its board).
var agySwarmsRoute = Route{Method: "GET", Prefix: "/api/agy-swarms", Handle: func(o *Office, r *Request) {
	if o.Swarms == nil {
		Send(r.W, 404, map[string]string{"error": "Not found"})
		return
	}
	rest := strings.TrimPrefix(r.Path, "/api/agy-swarms")
	if rest == "" || rest == "/" {
		Send(r.W, 200, map[string][]agyswarm.Swarm{"swarms": o.Swarms.List()})
		return
	}
	id := strings.TrimPrefix(rest, "/")
	q := r.URL.Query()
	limit := int(num(q.Get("limit")))
	if limit <= 0 {
		limit = pageSize
	}
	board, err := o.Swarms.Read(id, num(q.Get("after")), min(limit, maxPage))
	if err != nil {
		Send(r.W, 404, map[string]string{"error": "No such swarm"})
		return
	}
	Send(r.W, 200, board)
}}

// githubRoute is GET /api/gh/pull, /api/gh/pull/diff, /api/gh/issue (each ?floor=&number=) and
// /api/gh/labels?floor=: what the issue and PR windows show beyond the board cards (internal/github).
var githubRoute = Route{Method: "GET", Prefix: "/api/gh/", Handle: func(o *Office, r *Request) {
	if o.GitHub == nil {
		Send(r.W, 404, map[string]string{"error": "No such floor"})
		return
	}
	o.GitHub(r.W, r.R)
}}

// changedFileRoute is GET /api/changes/file?floor=&worker=&path=&side=old|new: a changed picture in
// a worker's Changes window (internal/changes).
var changedFileRoute = Route{Paths: []string{"/api/changes/file"}, Handle: func(o *Office, r *Request) {
	if o.Changes == nil {
		Send(r.W, 404, map[string]string{"error": "No such floor"})
		return
	}
	o.Changes(r.W, r.R)
}}

// searchRoute is GET /api/search?q=&floor=: chat and terminal lines with the words in them.
var searchRoute = Route{Method: "GET", Paths: []string{"/api/search"}, Handle: func(o *Office, r *Request) {
	if o.Search == nil {
		Send(r.W, 200, map[string]any{"q": "", "chat": []any{}, "terminals": []any{}, "more": false})
		return
	}
	o.Search(r.W, r.R)
}}

// termDropRoute is POST /api/term/drop?floor=&worker=&name=: a file dropped into a worker's terminal.
var termDropRoute = Route{Paths: []string{"/api/term/drop"}, Handle: func(o *Office, r *Request) {
	if o.TermDrop == nil {
		Send(r.W, 404, map[string]string{"error": "No such floor"})
		return
	}
	o.TermDrop(r.W, r.R)
}}
