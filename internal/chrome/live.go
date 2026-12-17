package chrome

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// The harness's Browser pane: one tab of the office's browser drawn live (the browser's own
// screencast, JPEG frames) and driven by the person's mouse and keys, so they can watch a worker
// and take over, or sign in to a site for the workers to use.

// LiveIn is what the pane sends: an action on the tab it shows. Points are fractions of the frame
// (0 to 1), so the pane needn't know the page's size.
type LiveIn struct {
	T       string  `json:"t"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Button  string  `json:"button"`
	Count   int     `json:"count"`
	DX      float64 `json:"dx"`
	DY      float64 `json:"dy"`
	Key     string  `json:"key"`
	Code    string  `json:"code"`
	KeyCode int     `json:"keyCode"`
	Mods    int     `json:"mods"`
	Text    string  `json:"text"`
	URL     string  `json:"url"`
	ID      string  `json:"id"`
}

// LiveTab is a tab as the pane lists it.
type LiveTab struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	// Owner is the worker whose tab it is ("person" for the pane's own, "terminal" for office-web do).
	Owner string `json:"owner,omitempty"`
}

type liveOut struct {
	T      string    `json:"t"`
	Data   string    `json:"data,omitempty"`
	W      float64   `json:"w,omitempty"`
	H      float64   `json:"h,omitempty"`
	Tabs   []LiveTab `json:"tabs,omitempty"`
	Active string    `json:"active,omitempty"`
	Text   string    `json:"text,omitempty"`
}

// Live serves the pane on ws until either side goes, starting the browser if it isn't running.
// tab is the tab to show first; "" is the last one opened.
func Live(ctx context.Context, dataDir string, s Settings, ws *websocket.Conn, tab string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make(chan liveOut, 8)
	frames := make(chan liveOut, 1) // only the newest frame waits
	go func() {
		for {
			var m liveOut
			select {
			case <-ctx.Done():
				return
			case m = <-out:
			case m = <-frames:
			}
			b, _ := json.Marshal(m)
			if ws.Write(ctx, websocket.MessageText, b) != nil {
				cancel()
				return
			}
		}
	}()
	say := func(m liveOut) {
		select {
		case out <- m:
		case <-ctx.Done():
		}
	}
	wsURL, err := Ensure(ctx, dataDir, s)
	if err != nil {
		say(liveOut{T: "error", Text: err.Error()})
		time.Sleep(200 * time.Millisecond)
		return err
	}
	c, err := Dial(ctx, wsURL)
	if err != nil {
		say(liveOut{T: "error", Text: err.Error()})
		return err
	}
	defer c.Close()
	go func() {
		select {
		case <-c.Done():
			say(liveOut{T: "error", Text: "The browser closed."})
			cancel()
		case <-ctx.Done():
		}
	}()

	v := &view{c: c, dataDir: dataDir}
	var size struct {
		sync.Mutex
		w, h float64
	}
	off := c.On(func(e Event) {
		if e.Method != "Page.screencastFrame" {
			return
		}
		var f struct {
			Data      string `json:"data"`
			SessionID int    `json:"sessionId"`
			Metadata  struct {
				DeviceWidth  float64 `json:"deviceWidth"`
				DeviceHeight float64 `json:"deviceHeight"`
			} `json:"metadata"`
		}
		if json.Unmarshal(e.Params, &f) != nil {
			return
		}
		go c.Call(ctx, e.Session, "Page.screencastFrameAck", map[string]any{"sessionId": f.SessionID}, nil)
		if t := v.current(); t == nil || t.Session != e.Session {
			return
		}
		size.Lock()
		size.w, size.h = f.Metadata.DeviceWidth, f.Metadata.DeviceHeight
		size.Unlock()
		m := liveOut{T: "frame", Data: f.Data, W: f.Metadata.DeviceWidth, H: f.Metadata.DeviceHeight}
		select {
		case <-frames: // drop the one the pane hasn't taken yet
		default:
		}
		select {
		case frames <- m:
		default:
		}
	})
	defer off()

	if err := v.show(ctx, tab); err != nil {
		say(liveOut{T: "error", Text: err.Error()})
		return err
	}
	defer v.stop()

	// The tabs, and which is shown, every second: titles change as pages load.
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			if tabs, err := v.tabs(ctx); err == nil {
				active := ""
				if cur := v.current(); cur != nil {
					active = cur.Target
				}
				say(liveOut{T: "tabs", Tabs: tabs, Active: active})
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()

	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return nil
		}
		var in LiveIn
		if json.Unmarshal(data, &in) != nil {
			continue
		}
		size.Lock()
		w, h := size.w, size.h
		size.Unlock()
		if err := v.do(ctx, in, w, h); err != nil {
			say(liveOut{T: "toast", Text: err.Error()})
		}
	}
}

// view is the tab the pane shows.
type view struct {
	c       *Conn
	dataDir string
	mu      sync.Mutex
	tab     *Tab
}

func (v *view) current() *Tab {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.tab
}

func (v *view) tabs(ctx context.Context) ([]LiveTab, error) {
	ts, err := Tabs(ctx, v.c)
	if err != nil {
		return nil, err
	}
	owners := Owners(v.dataDir)
	out := make([]LiveTab, 0, len(ts))
	for _, t := range ts {
		if strings.HasPrefix(t.URL, "devtools://") || strings.HasPrefix(t.URL, "chrome-extension://") {
			continue
		}
		out = append(out, LiveTab{ID: t.ID, Title: t.Title, URL: t.URL, Owner: owners[t.ID]})
	}
	return out, nil
}

// show switches the pane to tab (the newest when ""), opening one when the browser has none.
func (v *view) show(ctx context.Context, id string) error {
	tabs, err := Tabs(ctx, v.c)
	if err != nil {
		return err
	}
	if id == "" && len(tabs) > 0 {
		id = tabs[0].ID // the browser lists the newest first
	}
	known := false
	for _, t := range tabs {
		known = known || t.ID == id
	}
	var tab *Tab
	if known {
		tab, err = Attach(ctx, v.c, id)
	} else {
		tab, err = NewTab(ctx, v.c, "about:blank")
		if err == nil {
			_ = Own(v.dataDir, "person", tab.Target)
		}
	}
	if err != nil {
		return err
	}
	v.stop()
	v.mu.Lock()
	v.tab = tab
	v.mu.Unlock()
	_ = v.c.Call(ctx, "", "Target.activateTarget", map[string]any{"targetId": tab.Target}, nil)
	return tab.Call(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": 60, "maxWidth": 1600, "maxHeight": 1200}, nil)
}

func (v *view) stop() {
	if t := v.current(); t != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = t.Call(ctx, "Page.stopScreencast", nil, nil)
		_ = t.C.Call(ctx, "", "Target.detachFromTarget", map[string]any{"sessionId": t.Session}, nil)
	}
}

// do carries out one of the pane's actions; w and h are the page's size in CSS pixels.
func (v *view) do(ctx context.Context, in LiveIn, w, h float64) error {
	switch in.T {
	case "tab":
		return v.show(ctx, in.ID)
	case "new":
		tab, err := NewTab(ctx, v.c, "about:blank")
		if err != nil {
			return err
		}
		_ = Own(v.dataDir, "person", tab.Target)
		return v.show(ctx, tab.Target)
	case "close":
		if in.ID == "" {
			return nil
		}
		err := v.c.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": in.ID}, nil)
		if t := v.current(); t != nil && t.Target == in.ID {
			v.mu.Lock()
			v.tab = nil
			v.mu.Unlock()
			return v.show(ctx, "")
		}
		return err
	}
	t := v.current()
	if t == nil {
		return errors.New("no tab is open")
	}
	x, y := in.X*w, in.Y*h
	switch in.T {
	case "go":
		u := strings.TrimSpace(in.URL)
		if u == "" {
			return nil
		}
		if !strings.Contains(u, "://") && !strings.HasPrefix(u, "about:") {
			if strings.Contains(u, ".") && !strings.Contains(u, " ") {
				u = "https://" + u
			} else {
				u = "https://www.google.com/search?q=" + url.QueryEscape(u)
			}
		}
		go t.Call(context.Background(), "Page.navigate", map[string]any{"url": u}, nil)
	case "back", "forward":
		js := map[string]string{"back": "history.back()", "forward": "history.forward()"}[in.T]
		return t.Eval(ctx, js, nil)
	case "reload":
		return t.Call(ctx, "Page.reload", nil, nil)
	case "down", "up":
		button := in.Button
		if button == "" {
			button = "left"
		}
		typ := map[string]string{"down": "mousePressed", "up": "mouseReleased"}[in.T]
		return t.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": button, "clickCount": max(in.Count, 1), "modifiers": in.Mods}, nil)
	case "move":
		return t.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y, "modifiers": in.Mods}, nil)
	case "wheel":
		return t.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": in.DX, "deltaY": in.DY, "modifiers": in.Mods}, nil)
	case "key":
		// A character with no Ctrl or Cmd types itself; anything else is a raw key, so shortcuts work.
		printable := len([]rune(in.Key)) == 1 && in.Mods&(2|4) == 0
		down := map[string]any{"type": "rawKeyDown", "key": in.Key, "code": in.Code, "windowsVirtualKeyCode": in.KeyCode, "modifiers": in.Mods}
		if printable || in.Key == "Enter" {
			down["type"] = "keyDown"
			down["text"] = map[bool]string{true: in.Key, false: "\r"}[printable]
		}
		if err := t.Call(ctx, "Input.dispatchKeyEvent", down, nil); err != nil {
			return err
		}
		return t.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": in.Key, "code": in.Code, "windowsVirtualKeyCode": in.KeyCode, "modifiers": in.Mods}, nil)
	case "paste":
		return t.Type(ctx, in.Text)
	}
	return nil
}
