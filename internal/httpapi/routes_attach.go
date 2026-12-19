package httpapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/kritnambutt/hive-deck/internal/attach"
)

// attachRoute is POST /api/attach?name=: a file attached to a new session's prompt in the harness's
// composer (src/client/harness/attachments.ts), kept on this machine (internal/attach) for the agent
// to open by the path it answers with.
var attachRoute = Route{Method: "POST", Paths: []string{"/api/attach"}, Handle: func(o *Office, r *Request) {
	fail := func(status int, msg string) { Send(r.W, status, map[string]string{"error": msg}) }
	if !SameOrigin(r.R, o.Cfg) {
		fail(403, "Forbidden")
		return
	}
	if o.Cfg.DataDir == "" {
		fail(404, "This office keeps no files")
		return
	}
	tooBig := fmt.Sprintf("That file is too big to attach (%d GB at most)", attach.MaxBytes>>30)
	if r.R.ContentLength > attach.MaxBytes {
		fail(413, tooBig)
		return
	}
	q := r.R.URL.Query()
	body := http.MaxBytesReader(r.W, r.R.Body, attach.MaxBytes+1)
	path, size, err := attach.Keep(attach.Dir(o.Cfg.DataDir), Str(q.Get("name"), 256), Str(r.R.Header.Get("Content-Type"), 128), body, attach.MaxBytes)
	switch {
	case errors.Is(err, attach.ErrTooLarge):
		fail(413, tooBig)
	case err != nil:
		fail(500, "The office could not keep that file")
	default:
		Send(r.W, 200, map[string]any{"path": path, "size": size})
	}
}}
