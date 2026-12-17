package chrome

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Tab is one page of the browser, reached through its own session on a connection.
type Tab struct {
	C       *Conn
	Target  string
	Session string
}

// TargetInfo is a tab as the browser lists it.
type TargetInfo struct {
	ID    string `json:"targetId"`
	Type  string `json:"type"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Tabs are the browser's open pages.
func Tabs(ctx context.Context, c *Conn) ([]TargetInfo, error) {
	var r struct {
		TargetInfos []TargetInfo `json:"targetInfos"`
	}
	if err := c.Call(ctx, "", "Target.getTargets", nil, &r); err != nil {
		return nil, err
	}
	var pages []TargetInfo
	for _, t := range r.TargetInfos {
		if t.Type == "page" {
			pages = append(pages, t)
		}
	}
	return pages, nil
}

// NewTab opens a tab on url and attaches to it.
func NewTab(ctx context.Context, c *Conn, url string) (*Tab, error) {
	if url == "" {
		url = "about:blank"
	}
	var r struct {
		TargetID string `json:"targetId"`
	}
	if err := c.Call(ctx, "", "Target.createTarget", map[string]any{"url": url}, &r); err != nil {
		return nil, err
	}
	return Attach(ctx, c, r.TargetID)
}

// Attach attaches to an open tab.
func Attach(ctx context.Context, c *Conn, target string) (*Tab, error) {
	var r struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.Call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, &r); err != nil {
		return nil, err
	}
	t := &Tab{C: c, Target: target, Session: r.SessionID}
	for _, m := range []string{"Page.enable", "Runtime.enable"} {
		if err := t.Call(ctx, m, nil, nil); err != nil {
			return nil, err
		}
	}
	// Out of sight the browser calls itself HeadlessChrome, which sites answer with a bot check.
	var v struct {
		UserAgent string `json:"userAgent"`
	}
	if c.Call(ctx, "", "Browser.getVersion", nil, &v) == nil && strings.Contains(v.UserAgent, "HeadlessChrome") {
		_ = t.Call(ctx, "Network.setUserAgentOverride", map[string]any{"userAgent": strings.ReplaceAll(v.UserAgent, "HeadlessChrome", "Chrome")}, nil)
	}
	return t, nil
}

// Call runs a DevTools method in the tab.
func (t *Tab) Call(ctx context.Context, method string, params, out any) error {
	return t.C.Call(ctx, t.Session, method, params, out)
}

// Eval runs JavaScript in the page and reads its value (awaited, when it's a promise) into out.
func (t *Tab) Eval(ctx context.Context, js string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := t.Call(ctx, "Runtime.evaluate", map[string]any{"expression": js, "returnByValue": true, "awaitPromise": true}, &r); err != nil {
		return err
	}
	if r.Exception != nil {
		msg := r.Exception.Exception.Description
		if msg == "" {
			msg = r.Exception.Text
		}
		return errors.New("the page's script failed: " + msg)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

// Navigate loads url and waits for it.
func (t *Tab) Navigate(ctx context.Context, url string) error {
	var r struct {
		ErrorText string `json:"errorText"`
	}
	if err := t.Call(ctx, "Page.navigate", map[string]any{"url": url}, &r); err != nil {
		return err
	}
	if r.ErrorText != "" {
		return fmt.Errorf("couldn't open %s: %s", url, r.ErrorText)
	}
	t.Settle(ctx, 15*time.Second)
	return nil
}

// Settle waits, up to limit, for the page to finish loading, then a moment more for its scripts.
func (t *Tab) Settle(ctx context.Context, limit time.Duration) {
	deadline := time.Now().Add(limit)
	time.Sleep(150 * time.Millisecond)
	for time.Now().Before(deadline) {
		var state string
		if t.Eval(ctx, "document.readyState", &state) == nil && state == "complete" {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	time.Sleep(400 * time.Millisecond)
}

// Click presses the left button at a point in the page's viewport, count times.
func (t *Tab) Click(ctx context.Context, x, y float64, count int) error {
	if count < 1 {
		count = 1
	}
	if err := t.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, nil); err != nil {
		return err
	}
	for i := 1; i <= count; i++ {
		for _, typ := range []string{"mousePressed", "mouseReleased"} {
			if err := t.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": "left", "clickCount": i}, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// Type types text where the keyboard focus is.
func (t *Tab) Type(ctx context.Context, text string) error {
	return t.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil)
}

// keys are the named keys Key takes: key, code and Windows key code.
var keys = map[string][3]any{
	"enter": {"Enter", "Enter", 13}, "tab": {"Tab", "Tab", 9}, "escape": {"Escape", "Escape", 27}, "esc": {"Escape", "Escape", 27},
	"backspace": {"Backspace", "Backspace", 8}, "delete": {"Delete", "Delete", 46}, "space": {" ", "Space", 32},
	"up": {"ArrowUp", "ArrowUp", 38}, "down": {"ArrowDown", "ArrowDown", 40}, "left": {"ArrowLeft", "ArrowLeft", 37}, "right": {"ArrowRight", "ArrowRight", 39},
	"pageup": {"PageUp", "PageUp", 33}, "pagedown": {"PageDown", "PageDown", 34}, "home": {"Home", "Home", 36}, "end": {"End", "End", 35},
}

// Key presses named keys one after another, such as "down down enter"; a chord such as ctrl+a or
// cmd+a holds its modifiers.
func (t *Tab) Key(ctx context.Context, spec string) error {
	for _, chord := range strings.Fields(strings.ToLower(spec)) {
		parts := strings.Split(chord, "+")
		name, mods := parts[len(parts)-1], 0
		for _, m := range parts[:len(parts)-1] {
			switch m {
			case "alt", "option":
				mods |= 1
			case "ctrl", "control":
				mods |= 2
			case "cmd", "meta", "command":
				mods |= 4
			case "shift":
				mods |= 8
			default:
				return fmt.Errorf("unknown modifier %q", m)
			}
		}
		k, ok := keys[name]
		if !ok && len([]rune(name)) == 1 {
			r := strings.ToUpper(name)
			k, ok = [3]any{name, "Key" + r, int([]rune(r)[0])}, true
		}
		if !ok {
			return fmt.Errorf("unknown key %q: use enter, tab, escape, backspace, delete, space, up, down, left, right, pageup, pagedown, home, end or a letter", name)
		}
		for _, typ := range []string{"keyDown", "keyUp"} {
			p := map[string]any{"type": typ, "key": k[0], "code": k[1], "windowsVirtualKeyCode": k[2], "modifiers": mods}
			if typ == "keyDown" && mods&^8 == 0 {
				if s, _ := k[0].(string); len([]rune(s)) == 1 || s == "Enter" {
					p["text"] = map[string]string{"Enter": "\r"}[s]
					if p["text"] == "" {
						p["text"] = s
					}
				}
			}
			if err := t.Call(ctx, "Input.dispatchKeyEvent", p, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// Screenshot is a picture of what the tab shows: "png", or "jpeg" at quality.
func (t *Tab) Screenshot(ctx context.Context, format string, quality int) ([]byte, error) {
	params := map[string]any{"format": format}
	if format == "jpeg" {
		params["quality"] = quality
	}
	// On a Retina screen the picture would be twice the page's size; shrink it to CSS pixels, the
	// ones Click takes, so a point in the picture is a point to click.
	var view struct{ W, H, DPR float64 }
	if t.Eval(ctx, `({W: innerWidth, H: innerHeight, DPR: devicePixelRatio})`, &view) == nil && view.DPR > 1 {
		params["clip"] = map[string]any{"x": 0, "y": 0, "width": view.W, "height": view.H, "scale": 1 / view.DPR}
	}
	var r struct {
		Data string `json:"data"`
	}
	if err := t.Call(ctx, "Page.captureScreenshot", params, &r); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(r.Data)
}

// Close closes the tab.
func (t *Tab) Close(ctx context.Context) error {
	return t.C.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": t.Target}, nil)
}
