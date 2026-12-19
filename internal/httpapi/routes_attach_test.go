package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachKeepsAFileForTheComposer(t *testing.T) {
	o, srv := office(t)
	c := newClient(t, srv)
	if res, _ := c.do("POST", "/api/attach?name=a.txt", "hi"); res.StatusCode != 401 {
		t.Fatalf("attach signed out = %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)
	if res, _ := c.do("POST", "/api/attach?name=a.txt", "hi"); res.StatusCode != 403 {
		t.Fatalf("attach from another site = %d", res.StatusCode)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/api/attach?name="+strings.ReplaceAll("My clip.mp4", " ", "%20"), strings.NewReader("movie"))
	req.Header.Set("Origin", srv.URL)
	req.Header.Set("Content-Type", "video/mp4")
	res, err := c.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var got struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	if res.StatusCode != 200 || json.Unmarshal(b, &got) != nil {
		t.Fatalf("attach = %d %s", res.StatusCode, b)
	}
	if got.Size != 5 || filepath.Base(got.Path) != "My-clip.mp4" || !strings.HasPrefix(got.Path, filepath.Join(o.Cfg.DataDir, "attachments")) {
		t.Fatalf("attach answered %+v", got)
	}
	if body, _ := os.ReadFile(got.Path); string(body) != "movie" {
		t.Fatalf("kept %q", body)
	}
}
