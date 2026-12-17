package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// A signed-in browser makes a code, and a phone trades it for a session once.
func TestPairPhone(t *testing.T) {
	o, srv := office(t)
	key := strings.TrimPrefix(o.SignInLink(), "/login#key=")
	computer := newClient(t, srv)
	if res, _ := computer.do("POST", "/api/pair", ""); res.StatusCode != 401 {
		t.Fatalf("pair signed out = %d", res.StatusCode)
	}
	computer.do("POST", "/api/link", `{"key":"`+key+`"}`)
	res, body := computer.do("POST", "/api/pair", "")
	var got struct {
		Code  string `json:"code"`
		Until int64  `json:"until"`
	}
	if res.StatusCode != 200 || json.Unmarshal([]byte(body), &got) != nil || len(got.Code) != 6 || got.Until == 0 {
		t.Fatalf("pair = %d %s", res.StatusCode, body)
	}

	phone := newClient(t, srv)
	if res, _ := phone.do("POST", "/api/pair/use", `{"code":"abcdef"}`); res.StatusCode != 401 {
		t.Fatalf("wrong code = %d", res.StatusCode)
	}
	if res, _ := phone.do("POST", "/api/pair/use", `{"code":"`+got.Code+`"}`); res.StatusCode != 200 {
		t.Fatalf("use = %d", res.StatusCode)
	}
	if res, body := phone.do("GET", "/api/whoami", ""); res.StatusCode != 200 || !strings.Contains(body, `"admin":true`) {
		t.Fatalf("phone whoami = %d %s", res.StatusCode, body)
	}
	if res, _ := newClient(t, srv).do("POST", "/api/pair/use", `{"code":"`+got.Code+`"}`); res.StatusCode != 401 {
		t.Fatalf("second use = %d", res.StatusCode)
	}
}
