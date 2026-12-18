package office

// A worker as the phone sees it (/lite): its conversation as a chat and the folder it works in.
// GET /api/conversation?floor=&worker=[&mark=] is the chat (internal/convo); with the mark the
// phone last got and nothing new, it answers {"same":true}. GET /api/workfiles?floor=&worker=&path=
// lists a folder or sends a file (&download=1 to save it); POST with &name= puts a file in a folder
// (internal/workfiles).

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/kritnambutt/hive-deck/internal/convo"
	"github.com/kritnambutt/hive-deck/internal/httpapi"
	"github.com/kritnambutt/hive-deck/internal/workfiles"
)

// maxFileView is the biggest file the phone is sent to look at (a download may be any size).
const maxFileView = 2 << 20

// viewedWorker is the floor and worker a request names, or false once it has answered why not.
func (o *Office) viewedWorker(w http.ResponseWriter, r *http.Request) (*Floor, string, bool) {
	q := r.URL.Query()
	o.mu.Lock()
	f := o.floor(q.Get("floor"))
	o.mu.Unlock()
	if f == nil {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such floor"})
		return nil, "", false
	}
	id := httpapi.Str(q.Get("worker"), 64)
	if _, ok := f.workers.Get(id); !ok {
		httpapi.Send(w, http.StatusNotFound, map[string]string{"error": "No such worker"})
		return nil, "", false
	}
	return f, id, true
}

func (o *Office) serveConversation(w http.ResponseWriter, r *http.Request) {
	f, id, ok := o.viewedWorker(w, r)
	if !ok {
		return
	}
	var chat convo.Chat
	if file, format := f.workers.Conversation(id); file != "" {
		var err error
		if chat, err = convo.Read(file, format); err != nil && len(chat.Messages) == 0 {
			chat = convo.FromLog(f.workers.Journal().Tail(id, 2000))
		}
	} else {
		chat = convo.FromLog(f.workers.Journal().Tail(id, 2000))
	}
	if m := r.URL.Query().Get("mark"); m != "" && m == chat.Mark {
		httpapi.Send(w, http.StatusOK, map[string]any{"same": true, "mark": chat.Mark})
		return
	}
	httpapi.Send(w, http.StatusOK, chat)
}

func (o *Office) serveWorkFiles(w http.ResponseWriter, r *http.Request) {
	f, id, ok := o.viewedWorker(w, r)
	if !ok {
		return
	}
	serveWorkDir(w, r, f.workers.WorkDir(id), r.Method == http.MethodGet || httpapi.SameOrigin(r, o.cfg))
}

// serveWorkDir answers /api/workfiles for the folder root; a POST is only taken when sameOrigin.
func serveWorkDir(w http.ResponseWriter, r *http.Request, root string, sameOrigin bool) {
	fail := func(status int, msg string) { httpapi.Send(w, status, map[string]string{"error": msg}) }
	q := r.URL.Query()
	rel := httpapi.Str(q.Get("path"), 4096)
	why := func(err error) {
		switch {
		case errors.Is(err, workfiles.ErrOutside):
			fail(http.StatusForbidden, "That isn't in the worker's folder")
		case errors.Is(err, workfiles.ErrName):
			fail(http.StatusBadRequest, "That isn't a name a file can have")
		case errors.Is(err, workfiles.ErrNotFound):
			fail(http.StatusNotFound, "There's nothing there")
		default:
			fail(http.StatusInternalServerError, "The office couldn't do that")
		}
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !sameOrigin {
			fail(http.StatusForbidden, "Forbidden")
			return
		}
		body, err := httpapi.ReadBody(r, workfiles.MaxUpload)
		if err != nil {
			fail(http.StatusRequestEntityTooLarge, "That file is too big (25 MB at most)")
			return
		}
		saved, err := workfiles.Save(root, rel, httpapi.Str(q.Get("name"), 512), body)
		if err != nil {
			why(err)
			return
		}
		httpapi.Send(w, http.StatusOK, map[string]string{"path": saved})
		return
	default:
		fail(http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	full, clean, err := workfiles.Resolve(root, rel)
	if err != nil {
		why(err)
		return
	}
	st, err := os.Stat(full)
	if err != nil {
		why(workfiles.ErrNotFound)
		return
	}
	if st.IsDir() {
		folder, err := workfiles.List(root, clean)
		if err != nil {
			why(err)
			return
		}
		httpapi.Send(w, http.StatusOK, folder)
		return
	}
	download := q.Get("download") == "1"
	if !download && st.Size() > maxFileView {
		fail(http.StatusRequestEntityTooLarge, "That file is too big to show: download it instead")
		return
	}
	file, err := os.Open(full)
	if err != nil {
		why(workfiles.ErrNotFound)
		return
	}
	defer file.Close()
	h := w.Header()
	h.Set("cache-control", "no-store")
	h.Set("x-content-type-options", "nosniff")
	h.Set("content-security-policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox")
	h.Set("cross-origin-resource-policy", "same-origin")
	if download {
		h.Set("content-type", "application/octet-stream")
		h.Set("content-disposition", "attachment; filename*=UTF-8''"+urlEscape(st.Name()))
	} else {
		h.Set("content-type", workfiles.Type(st.Name()))
	}
	http.ServeContent(w, r, "", st.ModTime().Truncate(time.Second), file)
}

// urlEscape is s as RFC 5987 wants it in a header: every byte but the plain ones %-escaped.
func urlEscape(s string) string {
	var b bytes.Buffer
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strconv.FormatUint(uint64(c)>>4, 16) + strconv.FormatUint(uint64(c)&15, 16))
		}
	}
	return b.String()
}
