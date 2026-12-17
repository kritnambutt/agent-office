package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// The Pair a phone window asks where a phone opens the office, and an admin puts it on Tailscale.
func TestPhoneRoute(t *testing.T) {
	o, srv := office(t)
	proxy := ""
	o.Phone.Find = func() string { return "/bin/tailscale" }
	o.Phone.Run = func(_ context.Context, args ...string) (string, error) {
		switch {
		case args[0] == "status":
			return `{"BackendState":"Running","CertDomains":["mac.tail1.ts.net"],"Self":{"DNSName":"mac.tail1.ts.net."}}`, nil
		case args[1] == "status":
			return `{"Web":{"mac.tail1.ts.net:443":{"Handlers":{"/":{"Proxy":"` + proxy + `"}}}}}`, nil
		default:
			proxy = args[len(args)-1]
			return "Available within your tailnet:", nil
		}
	}
	c := newClient(t, srv)
	if res, _ := c.do("GET", "/api/phone", ""); res.StatusCode != 401 {
		t.Fatalf("signed out = %d", res.StatusCode)
	}
	c.do("POST", "/api/link", `{"key":"`+strings.TrimPrefix(o.SignInLink(), "/login#key=")+`"}`)
	res, body := c.do("GET", "/api/phone", "")
	if res.StatusCode != 200 || !strings.Contains(body, `"state":"off"`) || !strings.Contains(body, `"host":"mac.tail1.ts.net"`) {
		t.Fatalf("get = %d %s", res.StatusCode, body)
	}
	if res, _ := c.do("POST", "/api/phone", `{"on":true}`); res.StatusCode != 403 {
		t.Fatalf("post from another page = %d", res.StatusCode)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/api/phone", strings.NewReader(`{"on":true}`))
	req.Header.Set("Origin", srv.URL)
	resp, err := c.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var got struct{ State, URL string }
	if resp.StatusCode != 200 || json.Unmarshal(raw, &got) != nil || got.State != "on" || got.URL != "https://mac.tail1.ts.net" {
		t.Fatalf("on = %d %s", resp.StatusCode, raw)
	}
}
