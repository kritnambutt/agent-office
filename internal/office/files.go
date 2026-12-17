package office

// The 🔎 search, across chat and the terminals of a floor's workers, and files dropped or pasted
// into a worker's terminal (src/server/http/routes/search.ts and files.ts).

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/httpapi"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/search"
	"github.com/kritnambutt/agent-office/internal/workers"
)

// The most chat lines, and lines per worker's terminal, a search answers with.
const (
	searchChatHits     = 50
	searchTerminalHits = 25
)

type searchResults struct {
	Q         string                `json:"q"`
	Chat      []protocol.ChatLine   `json:"chat"`
	Terminals []workers.TerminalHit `json:"terminals"`
	More      bool                  `json:"more"`
}

// chat lines whose text or sender holds needle (a search.Key), newest first.
func (c *chatLog) search(needle string, limit int) (hits []protocol.ChatLine, more bool) {
	hits = []protocol.ChatLine{}
	for i := len(c.lines) - 1; i >= 0; i-- {
		l := c.lines[i]
		if !strings.Contains(search.Key(l.Name+": "+l.Text), needle) {
			continue
		}
		if len(hits) == limit {
			return hits, true
		}
		hits = append(hits, l)
	}
	return hits, false
}

// serveSearch is GET /api/search?q=&floor=: chat lines, and lines of the terminals of every worker
// on that floor, with the words in them.
func (o *Office) serveSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	q := r.URL.Query()
	text := httpapi.Str(q.Get("q"), search.Max)
	out := searchResults{Q: text, Chat: []protocol.ChatLine{}, Terminals: []workers.TerminalHit{}}
	needle := search.Key(text)
	if len([]rune(needle)) < search.Min {
		httpapi.Send(w, http.StatusOK, out)
		return
	}
	o.mu.Lock()
	chat, moreChat := o.chat.search(needle, searchChatHits)
	f := o.floor(q.Get("floor"))
	o.mu.Unlock()
	out.Chat, out.More = chat, moreChat
	if f != nil {
		hits, more := f.workers.Search(needle, searchTerminalHits)
		out.Terminals, out.More = hits, out.More || more
	}
	httpapi.Send(w, http.StatusOK, out)
}

// serveTermDrop is POST /api/term/drop?floor=&worker=&name=: a file dropped or pasted into a
// worker's terminal, kept on this machine for the terminal to type its path.
func (o *Office) serveTermDrop(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { httpapi.Send(w, status, map[string]string{"error": msg}) }
	if r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !httpapi.SameOrigin(r, o.cfg) {
		fail(http.StatusForbidden, "Forbidden")
		return
	}
	q := r.URL.Query()
	o.mu.Lock()
	f := o.floor(q.Get("floor"))
	o.mu.Unlock()
	if f == nil {
		fail(http.StatusNotFound, "No such floor")
		return
	}
	id := httpapi.Str(q.Get("worker"), 32)
	if _, ok := f.workers.Get(id); !ok {
		fail(http.StatusNotFound, "No such worker")
		return
	}
	tooBig := fmt.Sprintf("That file is too big to drop into a terminal (%d MB at most)", workers.DropMaxBytes/1024/1024)
	if n, err := strconv.ParseInt(r.Header.Get("Content-Length"), 10, 64); err == nil && n > workers.DropMaxBytes {
		fail(http.StatusRequestEntityTooLarge, tooBig)
		return
	}
	body, err := httpapi.ReadBody(r, workers.DropMaxBytes)
	if err != nil {
		if errors.Is(err, httpapi.ErrTooLarge) {
			fail(http.StatusRequestEntityTooLarge, tooBig)
		} else {
			fail(http.StatusBadRequest, "Bad request")
		}
		return
	}
	file := f.workers.Drop(id, httpapi.Str(q.Get("name"), 256), httpapi.Str(r.Header.Get("Content-Type"), 128), body)
	if file == "" {
		fail(http.StatusInternalServerError, "The office could not keep that file")
		return
	}
	httpapi.Send(w, http.StatusOK, map[string]string{"path": file})
}

// serveDocs is the bookshelf: the project's Markdown files, one to read, and the pictures in it
// (internal/docs).
func (o *Office) serveDocs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	o.mu.Lock()
	f := o.floor(q.Get("floor"))
	o.mu.Unlock()
	if f == nil {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such floor"})
		return
	}
	if r.URL.Path == "/api/docs" {
		httpapi.Send(w, http.StatusOK, f.docs.List())
		return
	}
	file := httpapi.Str(q.Get("path"), 4096)
	if file == "" {
		httpapi.Send(w, http.StatusBadRequest, map[string]string{"error": "Bad request"})
		return
	}
	switch r.URL.Path {
	case "/api/docs/file":
		text, fail := f.docs.Read(file)
		if fail != nil {
			httpapi.Send(w, fail.Status, map[string]string{"error": fail.Error})
			return
		}
		httpapi.Send(w, http.StatusOK, text)
	case "/api/docs/picture":
		typ, body, fail := f.docs.Picture(file)
		if fail != nil {
			httpapi.Send(w, fail.Status, map[string]string{"error": fail.Error})
			return
		}
		h := w.Header()
		h.Set("content-type", typ)
		h.Set("content-length", strconv.Itoa(len(body)))
		h.Set("cache-control", "no-store")
		h.Set("x-content-type-options", "nosniff")
		h.Set("content-security-policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		h.Set("cross-origin-resource-policy", "same-origin")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	default:
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	}
}
