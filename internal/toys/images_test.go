package toys

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestImages(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/cat.png":
			// No content type: it's sniffed.
			w.Header().Set("content-type", "application/octet-stream")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nrest"))
		case "/page":
			w.Header().Set("content-type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>"))
		case "/text":
			w.Header().Set("content-type", "text/plain")
			_, _ = w.Write([]byte("hello"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	im := NewImages()
	if got := im.Get(srv.URL + "/cat.png"); got.Status != 0 || got.Type != "image/png" {
		t.Fatalf("png: %+v", got)
	}
	im.Get(srv.URL + "/cat.png")
	if hits != 1 {
		t.Fatalf("fetched %d times, want once (cached)", hits)
	}
	if got := im.Get(srv.URL + "/page"); got.Status != 415 || !strings.Contains(got.Error, "web page") {
		t.Fatalf("page: %+v", got)
	}
	if got := im.Get(srv.URL + "/text"); got.Status != 415 || got.Error != "That link isn't an image (it's text/plain)" {
		t.Fatalf("text: %+v", got)
	}
	if got := im.Get(srv.URL + "/gone"); got.Status != 502 || !strings.HasSuffix(got.Error, "answered 404 Not Found") {
		t.Fatalf("404: %+v", got)
	}
	if got := im.Get("ftp://x/y.png"); got.Status != 400 {
		t.Fatalf("ftp: %+v", got)
	}
}
