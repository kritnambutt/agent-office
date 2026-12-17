package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func TestTunneled(t *testing.T) {
	lookup := func(port int) (protocol.ServiceInfo, bool, bool) {
		switch port {
		case 5173:
			return protocol.ServiceInfo{Port: 5173}, true, false
		case 3000:
			return protocol.ServiceInfo{}, false, true
		}
		return protocol.ServiceInfo{}, false, false
	}
	req := func(host string, h map[string]string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	for _, c := range []struct {
		host        string
		h           map[string]string
		port        int
		ok, tunnels bool
	}{
		{"localhost:5173", nil, 5173, true, true},
		{"localhost:4600", nil, 0, false, false},                                            // the office
		{"localhost:3000", nil, 3000, false, true},                                          // gone
		{"localhost:9999", nil, 0, false, false},                                            // never served
		{"box.ts.net:5173", nil, 5173, true, true},                                          // on the tailnet
		{"other.example:5173", nil, 0, false, false},                                        // someone else's name
		{"localhost:5173", map[string]string{"X-Agent-Office-Relay": "1"}, 0, false, false}, // relayed back
		{"office.example", map[string]string{ServiceHeader: "5173"}, 5173, true, true},
		{"office.example", map[string]string{ServiceHeader: "9999"}, 9999, false, true},
		{"office.example", map[string]string{ServiceHeader: "4600"}, 4600, false, true},
		{"office.example", map[string]string{ServiceHeader: "x"}, 0, false, true},
	} {
		port, _, ok, tunnels := Tunneled(req(c.host, c.h), 4600, "box.ts.net", lookup)
		if port != c.port || ok != c.ok || tunnels != c.tunnels {
			t.Errorf("%s %v: %d %v %v", c.host, c.h, port, ok, tunnels)
		}
	}
}

func TestRelay(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Seen-Host", r.Host)
		w.Header().Set("X-Seen-Cookie", r.Header.Get("Cookie"))
		w.Header().Set("X-Seen-Relay", r.Header.Get("X-Agent-Office-Relay"))
		w.Header().Set("X-Seen-Service", r.Header.Get(ServiceHeader))
		io.WriteString(w, "hi "+r.URL.Path)
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	port, _ := strconv.Atoi(u.Port())
	svc := protocol.ServiceInfo{Port: float64(port), Host: "127.0.0.1", Command: "vite"}

	r := httptest.NewRequest("GET", "/a", nil)
	r.Host = "box.ts.net:5173"
	r.Header.Set(ServiceHeader, "5173")
	r.Header.Set("Cookie", "theirs=1")
	w := httptest.NewRecorder()
	Relay(w, r, svc)
	h := w.Result().Header
	if w.Body.String() != "hi /a" || h.Get("X-Seen-Host") != "localhost:"+u.Port() || h.Get("X-Seen-Relay") != "1" || h.Get("X-Seen-Service") != "" || h.Get("X-Seen-Cookie") != "theirs=1" {
		t.Fatalf("%d %q %v", w.Code, w.Body.String(), h)
	}

	up.Close()
	w = httptest.NewRecorder()
	Relay(w, httptest.NewRequest("GET", "/", nil), svc)
	if w.Code != 502 {
		t.Fatal(w.Code)
	}
}
