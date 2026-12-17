package httpapi

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func apiCall(t *testing.T, url, auth string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestOfficeAPIToken(t *testing.T) {
	o, srv := office(t)
	// Off without a token.
	if code, body := apiCall(t, srv.URL+"/api/v1/workers", "Bearer x"); code != 404 || !strings.Contains(body, APITokenEnv) {
		t.Fatalf("off: %d %s", code, body)
	}
	o.APIToken = "s3cret-token"
	o.OfficeAPI = func(w http.ResponseWriter, r *http.Request) { Send(w, 200, map[string]string{"path": r.URL.Path}) }
	for _, auth := range []string{"", "Bearer", "Bearer wrong", "Basic s3cret-token", "s3cret-token", "Bearer s3cret-token2"} {
		if code, _ := apiCall(t, srv.URL+"/api/v1/workers", auth); code != 401 {
			t.Errorf("%q: %d", auth, code)
		}
	}
	// A signed-in browser's cookie isn't the token.
	c := newClient(t, srv)
	if res, _ := c.do("POST", "/login", `{"password":"hunter2"}`); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	if res, _ := c.do("GET", "/api/v1/workers", ""); res.StatusCode != 401 {
		t.Fatalf("with a cookie: %d", res.StatusCode)
	}
	if code, body := apiCall(t, srv.URL+"/api/v1/workers", "Bearer s3cret-token"); code != 200 || !strings.Contains(body, "/api/v1/workers") {
		t.Fatalf("with the token: %d %s", code, body)
	}
	o.OfficeAPI = nil
	if code, _ := apiCall(t, srv.URL+"/api/v1/workers", "Bearer s3cret-token"); code != 503 {
		t.Fatalf("still opening: %d", code)
	}
}
