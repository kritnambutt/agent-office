package webtools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/kritnambutt/hive-deck/internal/chrome"
)

// The browser tools against a real browser, when one is installed: open a page, read its controls,
// type into a field and press its button by number.
func TestBrowserTools(t *testing.T) {
	if os.Getenv("CI") != "" && os.Getenv("AGENT_OFFICE_CHROME") == "" {
		t.Skip("CI runners' Chrome may not start without a sandbox; set AGENT_OFFICE_CHROME to run it")
	}
	if _, err := chrome.Find(""); err != nil {
		t.Skip(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/done" {
			w.Write([]byte(`<title>Done</title><p>You searched for ` + r.URL.Query().Get("q") + `</p>`))
			return
		}
		w.Write([]byte(`<title>Form</title><h1>Find a car</h1><form action="/done"><input name="q" placeholder="Search"><button>Go</button></form><img src="/car.jpg" alt="car">`))
	}))
	defer srv.Close()
	data := t.TempDir()
	b := &Browser{DataDir: data, Owner: "w1"}
	tl := &Tools{Browser: b}
	defer chrome.Quit(context.Background(), data)
	ctx := context.Background()
	call := func(name string, a args) string {
		t.Helper()
		parts, err := tl.browserTool(ctx, name, a)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return parts[0].Text
	}
	out := call("browser_open", args{URL: srv.URL})
	for _, want := range []string{"# Find a car", `[1] input:text "Search"`, `[2] button "Go"`} {
		if !strings.Contains(out, want) {
			t.Errorf("open: no %q in\n%s", want, out)
		}
	}
	call("browser_type", args{Ref: 1, Text: "red car"})
	if out := call("browser_click", args{Ref: 2}); !strings.Contains(out, `"Done"`) {
		t.Errorf("click: %s", out)
	}
	if out := call("browser_read", args{}); !strings.Contains(out, "You searched for red car") {
		t.Errorf("read after: %s", out)
	}
	if out := call("browser_back", args{}); !strings.Contains(out, `"Form"`) {
		t.Errorf("back: %s", out)
	}
	if out := call("browser_read", args{Media: true}); !strings.Contains(out, "- image: "+srv.URL+"/car.jpg (car)") {
		t.Errorf("media: %s", out)
	}
	parts, err := tl.browserTool(ctx, "browser_screenshot", args{})
	if err != nil || len(parts[0].Image) < 1000 {
		t.Errorf("screenshot: %v", err)
	}
	if chrome.OwnedTab(data, "w1") == "" {
		t.Error("the tab isn't recorded as w1's")
	}
}
