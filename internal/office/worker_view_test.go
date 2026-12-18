package office

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The phone's Files tab: it lists and sends what's in the worker's folder, never as a page that
// could run, never anything outside it, and only takes uploads from the office's own pages.
func TestServeWorkDir(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "page.html"), []byte("<script>alert(1)</script>"), 0o644)
	os.WriteFile(filepath.Join(root, "shot.png"), []byte("\x89PNG"), 0o644)
	os.WriteFile(filepath.Join(root, ".git", "config"), []byte("token"), 0o644)
	os.WriteFile(filepath.Join(root, "big.log"), make([]byte, maxFileView+1), 0o644)
	call := func(method, query, body string, same bool) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		serveWorkDir(rec, httptest.NewRequest(method, "/api/workfiles?"+query, strings.NewReader(body)), root, same)
		return rec
	}

	rec := call("GET", "path=", "", true)
	var list struct{ Entries []struct{ Name string } }
	if json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != 200 || len(list.Entries) != 3 || list.Entries[0].Name != "src" {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	rec = call("GET", "path=src/page.html", "", true)
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("content-type"), "text/plain") || !strings.Contains(rec.Header().Get("content-security-policy"), "sandbox") || rec.Header().Get("x-content-type-options") != "nosniff" {
		t.Errorf("html: %d %v", rec.Code, rec.Header())
	}
	if rec = call("GET", "path=shot.png", "", true); rec.Header().Get("content-type") != "image/png" {
		t.Errorf("png: %v", rec.Header())
	}
	rec = call("GET", "path=src/page.html&download=1", "", true)
	if rec.Header().Get("content-type") != "application/octet-stream" || rec.Header().Get("content-disposition") != "attachment; filename*=UTF-8''page.html" {
		t.Errorf("download: %v", rec.Header())
	}
	if rec = call("GET", "path=big.log", "", true); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big: %d", rec.Code)
	}
	if rec = call("GET", "path=big.log&download=1", "", true); rec.Code != 200 || rec.Body.Len() != maxFileView+1 {
		t.Errorf("big download: %d", rec.Code)
	}
	for _, q := range []string{"path=.git/config", "path=../../etc/passwd&x=", "path=.git"} {
		if rec = call("GET", q, "", true); rec.Code == 200 && strings.Contains(rec.Body.String(), "token") {
			t.Errorf("%s leaked: %d %s", q, rec.Code, rec.Body)
		}
	}
	if rec = call("GET", "path=nope.txt", "", true); rec.Code != 404 {
		t.Errorf("missing: %d", rec.Code)
	}

	if rec = call("POST", "path=src&name=note.txt", "hello", false); rec.Code != 403 {
		t.Errorf("cross-site upload: %d", rec.Code)
	}
	rec = call("POST", "path=src&name=note.txt", "hello", true)
	if b, _ := os.ReadFile(filepath.Join(root, "src", "note.txt")); rec.Code != 200 || string(b) != "hello" || !strings.Contains(rec.Body.String(), `"src/note.txt"`) {
		t.Errorf("upload: %d %s", rec.Code, rec.Body)
	}
	if rec = call("POST", "path=.git&name=hooks", "x", true); rec.Code != 403 {
		t.Errorf("upload into .git: %d %s", rec.Code, rec.Body)
	}
	if rec = call("DELETE", "path=src/note.txt", "", true); rec.Code != 405 {
		t.Errorf("delete: %d", rec.Code)
	}
}

func TestURLEscape(t *testing.T) {
	if got := urlEscape("รูป 1.png"); got != "%e0%b8%a3%e0%b8%b9%e0%b8%9b%201.png" {
		t.Errorf("got %s", got)
	}
}
