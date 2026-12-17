package httpapi

import (
	"context"
	"encoding/json"
	"time"

	"github.com/coder/websocket"
	"github.com/kritnambutt/hive-deck/internal/chrome"
	"github.com/kritnambutt/hive-deck/internal/webtools"
)

// The office's browser and web tools, for the harness: Settings › Browser & web (/api/browser) and
// the Browser pane (/api/browser/live). Only the machine's owner (the office password, not an
// invited account) gets them: the browser holds the owner's sign-ins.

// browserState is what Settings › Browser & web shows.
type browserState struct {
	Browser chrome.Settings  `json:"browser"`
	Web     bool             `json:"web"`
	Cookies string           `json:"cookies"`
	Apps    []browserApp     `json:"apps"`
	Running bool             `json:"running"`
	Profile string           `json:"profile"`
	Tools   map[string]bool  `json:"tools"`
	Tabs    []chrome.LiveTab `json:"tabs"`
	// Imported is how many cookies an import just brought in.
	Imported int `json:"imported,omitempty"`
}

type browserApp struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
}

// browserChange is what Settings sends: only the fields it sets.
type browserChange struct {
	On      *bool   `json:"on"`
	App     *string `json:"app"`
	Window  *bool   `json:"window"`
	Web     *bool   `json:"web"`
	Cookies *string `json:"cookies"`
	Quit    bool    `json:"quit"`
	// Import brings a browser's cookies (only Sites', when given) into the office's browser.
	Import *string `json:"import"`
	Sites  string  `json:"sites"`
}

func owner(r *Request) bool { return r.Session != nil && r.Session.Account == nil }

var browserRoute = Route{Paths: []string{"/api/browser"}, Handle: func(o *Office, r *Request) {
	if !owner(r) {
		Send(r.W, 403, map[string]string{"error": "Only the office's owner can use its browser"})
		return
	}
	data := o.Cfg.DataDir
	imported := 0
	switch r.R.Method {
	case "GET":
	case "POST":
		if !SameOrigin(r.R, o.Cfg) {
			Send(r.W, 403, map[string]string{"error": "Forbidden"})
			return
		}
		raw, err := ReadBody(r.R, 4096)
		var c browserChange
		if err != nil || json.Unmarshal(raw, &c) != nil {
			Send(r.W, 400, map[string]string{"error": "Bad request"})
			return
		}
		if why := applyBrowserChange(data, c); why != "" {
			Send(r.W, 400, map[string]string{"error": why})
			return
		}
		if c.Import != nil {
			// macOS may be waiting for the person to answer the Keychain prompt.
			ctx, cancel := context.WithTimeout(r.R.Context(), 3*time.Minute)
			n, err := (&webtools.Tools{}).ImportCookies(ctx, data, *c.Import, webtools.SplitSites(c.Sites))
			cancel()
			if err != nil {
				Send(r.W, 400, map[string]string{"error": err.Error()})
				return
			}
			imported = n
		}
	default:
		Send(r.W, 405, map[string]string{"error": "Method not allowed"})
		return
	}
	st := readBrowserState(r.R.Context(), data)
	st.Imported = imported
	Send(r.W, 200, st)
}}

func applyBrowserChange(data string, c browserChange) string {
	s := chrome.Load(data)
	if c.On != nil {
		s.On = *c.On
	}
	if c.Window != nil {
		s.Window = *c.Window
	}
	if c.App != nil {
		if _, err := chrome.Find(*c.App); err != nil {
			return err.Error()
		}
		s.App = *c.App
	}
	if err := chrome.Save(data, s); err != nil {
		return err.Error()
	}
	if c.Web != nil {
		if err := webtools.SetEnabled(data, *c.Web); err != nil {
			return err.Error()
		}
	}
	if c.Cookies != nil {
		if err := webtools.SetCookies(data, *c.Cookies); err != nil {
			return err.Error()
		}
	}
	// Shown or not is how the browser starts, so it starts again for that to take.
	if c.Quit || c.Window != nil || c.App != nil {
		_ = chrome.Quit(context.Background(), data)
	}
	return ""
}

func readBrowserState(ctx context.Context, data string) browserState {
	st := browserState{Browser: chrome.Load(data), Web: webtools.Enabled(data), Cookies: webtools.Cookies(data), Profile: chrome.Profile(data), Tools: map[string]bool{}, Tabs: []chrome.LiveTab{}}
	for _, a := range chrome.Apps {
		_, err := chrome.Find(a)
		st.Apps = append(st.Apps, browserApp{a, err == nil})
	}
	for _, t := range []string{"yt-dlp", "gallery-dl", "ffmpeg"} {
		_, err := (&webtools.Tools{}).LookFor(t)
		st.Tools[t] = err == nil
	}
	if ws, ok := chrome.Endpoint(ctx, data); ok {
		st.Running = true
		if c, err := chrome.Dial(ctx, ws); err == nil {
			defer c.Close()
			if tabs, err := chrome.Tabs(ctx, c); err == nil {
				owners := chrome.Owners(data)
				for _, t := range tabs {
					st.Tabs = append(st.Tabs, chrome.LiveTab{ID: t.ID, Title: t.Title, URL: t.URL, Owner: owners[t.ID]})
				}
			}
		}
	}
	return st
}

// browserLiveRoute is the Browser pane's WebSocket: frames of a tab out, the person's mouse and keys in.
var browserLiveRoute = Route{Method: "GET", Paths: []string{"/api/browser/live"}, Handle: func(o *Office, r *Request) {
	if !owner(r) || !SameOrigin(r.R, o.Cfg) {
		Send(r.W, 403, map[string]string{"error": "Only the office's owner can use its browser"})
		return
	}
	// The origin was checked above, the way the office checks it (behind a proxy too).
	ws, err := websocket.Accept(r.W, r.R, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	defer ws.CloseNow()
	_ = chrome.Live(r.R.Context(), o.Cfg.DataDir, chrome.Load(o.Cfg.DataDir), ws, r.URL.Query().Get("tab"))
}}
