package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kritnambutt/hive-deck/internal/artifacts"
)

func TestArtifactRoutes(t *testing.T) {
	o, srv := office(t)
	o.Artifacts = artifacts.Open(t.TempDir())
	a, _ := o.Artifacts.Publish(artifacts.Publish{Title: "Plan", Kind: artifacts.HTML, Body: []byte("<h1>Plan</h1>")})
	c := newClient(t, srv)
	// Signed out: the page sends you to sign in and back, the API says no.
	if res, _ := c.do("GET", "/a/"+a.ID, ""); res.StatusCode != 302 || res.Header.Get("Location") != "/login?next=/a/"+a.ID {
		t.Fatalf("signed out page = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res, _ := c.do("GET", "/api/artifacts", ""); res.StatusCode != 401 {
		t.Fatalf("signed out list = %d", res.StatusCode)
	}
	c.do("POST", "/api/login", `{"password":"hunter2"}`)
	res, body := c.do("GET", "/a/"+a.ID, "")
	if res.StatusCode != 200 || body != "<h1>Plan</h1>" || !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "sandbox ") {
		t.Fatalf("page = %d %q %v", res.StatusCode, body, res.Header)
	}
	var list struct {
		Items []ArtifactView `json:"items"`
	}
	_, body = c.do("GET", "/api/artifacts", "")
	if json.Unmarshal([]byte(body), &list) != nil || len(list.Items) != 1 || list.Items[0].Opened == 0 {
		t.Fatalf("list = %s", body)
	}
	if res, _ := c.do("POST", "/api/artifacts/"+a.ID, `{"public":true}`); res.StatusCode != 403 {
		t.Fatalf("share from another site = %d", res.StatusCode)
	}
	send := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Origin", srv.URL)
		res, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	code, body := send("POST", "/api/artifacts/"+a.ID, `{"public":true}`)
	var shared ArtifactView
	if code != 200 || json.Unmarshal([]byte(body), &shared) != nil || shared.Public == "" {
		t.Fatalf("share = %d %s", code, body)
	}
	// Anyone with the link, signed in or not.
	if res, body := newClient(t, srv).do("GET", "/p/"+shared.Public, ""); res.StatusCode != 200 || body != "<h1>Plan</h1>" {
		t.Fatalf("public link = %d %q", res.StatusCode, body)
	}
	if code, _ := send("POST", "/api/artifacts/funnel", `{"on":true}`); code != 400 {
		t.Fatalf("funnel without tailscale = %d", code)
	}
	if code, body := send("POST", "/api/artifacts/clear", ""); code != 200 || body != `{"removed":0}` {
		t.Fatalf("clear = %d %s", code, body)
	}
	if code, _ := send("DELETE", "/api/artifacts/"+a.ID, ""); code != 200 {
		t.Fatalf("delete = %d", code)
	}
	if res, _ := newClient(t, srv).do("GET", "/p/"+shared.Public, ""); res.StatusCode != 404 {
		t.Fatalf("deleted public link = %d", res.StatusCode)
	}
	if res, _ := c.do("GET", "/a/"+a.ID, ""); res.StatusCode != 404 {
		t.Fatalf("deleted page = %d", res.StatusCode)
	}
}
