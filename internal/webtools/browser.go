package webtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/chrome"
	"golang.org/x/net/html"
)

// BrowserEnv, "on" in a worker's environment, gives it the browser tools; only the machine owner's
// workers get it, as the browser holds the owner's sign-ins.
const BrowserEnv = "AGENT_OFFICE_BROWSER"

// Browser is one agent's tab in the office's browser (internal/chrome), opened the first time it's
// needed and kept for the session.
type Browser struct {
	DataDir  string
	Settings chrome.Settings
	// Owner names whose tab it is (the worker's id), so a restarted session finds its tab again
	// and the harness can say whose a tab is.
	Owner string

	mu   sync.Mutex
	conn *chrome.Conn
	tab  *chrome.Tab
}

// page is the agent's tab, starting the browser and opening the tab when there's none.
func (b *Browser) page(ctx context.Context) (*chrome.Tab, error) {
	if b.conn != nil {
		select {
		case <-b.conn.Done():
			b.conn, b.tab = nil, nil
		default:
		}
	}
	if b.conn == nil {
		ws, err := chrome.Ensure(ctx, b.DataDir, b.Settings)
		if err != nil {
			return nil, err
		}
		if b.conn, err = chrome.Dial(ctx, ws); err != nil {
			return nil, err
		}
	}
	if b.tab != nil {
		// Still open? The person may have closed it in the browser.
		if tabs, err := chrome.Tabs(ctx, b.conn); err == nil {
			for _, t := range tabs {
				if t.ID == b.tab.Target {
					return b.tab, nil
				}
			}
		}
		b.tab = nil
	}
	if id := chrome.OwnedTab(b.DataDir, b.Owner); id != "" {
		if tabs, err := chrome.Tabs(ctx, b.conn); err == nil {
			for _, t := range tabs {
				if t.ID == id {
					if tab, err := chrome.Attach(ctx, b.conn, id); err == nil {
						b.tab = tab
						return tab, nil
					}
				}
			}
		}
	}
	tab, err := chrome.NewTab(ctx, b.conn, "about:blank")
	if err != nil {
		return nil, err
	}
	b.tab = tab
	_ = chrome.Own(b.DataDir, b.Owner, tab.Target)
	return tab, nil
}

// markJS numbers the page's links, buttons, fields and other controls (data-hd-ref) and lists them:
// [number, kind, name, in view, link].
const markJS = `(() => {
  for (const e of document.querySelectorAll('[data-hd-ref]')) e.removeAttribute('data-hd-ref');
  const sel = 'a[href],button,input:not([type=hidden]),select,textarea,summary,[role=button],[role=link],[role=tab],[role=menuitem],[role=checkbox],[role=radio],[role=option],[role=switch],[role=combobox],[role=searchbox],[contenteditable=""],[contenteditable=true],[onclick]';
  const out = [];
  let n = 0;
  for (const el of document.querySelectorAll(sel)) {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) continue;
    const st = getComputedStyle(el);
    if (st.visibility === 'hidden' || st.display === 'none' || el.disabled) continue;
    if (++n > 400) break;
    el.setAttribute('data-hd-ref', n);
    const tag = el.tagName.toLowerCase();
    const kind = el.getAttribute('role') || (tag === 'input' ? 'input:' + (el.type || 'text') : tag);
    let name = el.getAttribute('aria-label') || el.innerText || el.value || el.placeholder || el.title || el.getAttribute('alt') || '';
    if (!name && el.querySelector('img[alt]')) name = el.querySelector('img[alt]').alt;
    name = name.trim().replace(/\s+/g, ' ').slice(0, 80);
    out.push([n, kind, name, r.bottom > 0 && r.top < innerHeight ? 1 : 0, tag === 'a' ? el.href : '']);
  }
  return JSON.stringify(out);
})()`

// read is the tab's page: its text from start (at most chars), its controls by number, and with
// media its pictures and videos.
func (b *Browser) read(ctx context.Context, tab *chrome.Tab, start, chars int, media bool) (string, error) {
	var info struct {
		URL   string `json:"url"`
		HTML  string `json:"html"`
		Marks string `json:"marks"`
	}
	if err := tab.Eval(ctx, `({url: location.href, marks: `+markJS+`, html: document.documentElement.outerHTML})`, &info); err != nil {
		return "", err
	}
	base, _ := url.Parse(info.URL)
	if base == nil {
		base = &url.URL{}
	}
	doc, err := html.Parse(strings.NewReader(info.HTML))
	if err != nil {
		return "", err
	}
	p := Page{URL: info.URL}
	p.Title, p.Text = pageText(doc, base)
	if media {
		p.Media = pageMedia(doc, base)
	}
	if chars <= 0 {
		chars = 8000
	}
	var out strings.Builder
	out.WriteString(formatPage(p, start, chars))
	var marks [][]any
	_ = json.Unmarshal([]byte(info.Marks), &marks)
	if len(marks) > 0 {
		out.WriteString("\n\n## Controls (click or type into them by number)\n")
		for _, m := range marks {
			if len(m) < 5 {
				continue
			}
			line := fmt.Sprintf("[%v] %v", m[0], m[1])
			if name, _ := m[2].(string); name != "" {
				line += " \"" + name + "\""
			}
			if href, _ := m[4].(string); href != "" && !strings.HasPrefix(href, "javascript:") {
				line += " → " + href
			}
			if inView, _ := m[3].(float64); inView == 0 {
				line += " (scroll to see)"
			}
			out.WriteString(line + "\n")
		}
	}
	return out.String(), nil
}

// at scrolls control ref into view and returns its middle, in the viewport.
func at(ctx context.Context, tab *chrome.Tab, ref int) (float64, float64, error) {
	var p struct {
		X, Y  float64
		Found bool
	}
	js := fmt.Sprintf(`(() => { const el = document.querySelector('[data-hd-ref="%d"]'); if (!el) return {Found: false};
  el.scrollIntoView({block: 'center', inline: 'center'}); const r = el.getBoundingClientRect();
  return {Found: true, X: r.left + r.width / 2, Y: r.top + r.height / 2}; })()`, ref)
	if err := tab.Eval(ctx, js, &p); err != nil {
		return 0, 0, err
	}
	if !p.Found {
		return 0, 0, fmt.Errorf("there's no control %d on the page now: read it again for fresh numbers", ref)
	}
	return p.X, p.Y, nil
}

// where is the tab's title and address, after an action.
func where(ctx context.Context, tab *chrome.Tab) string {
	var w struct{ T, U string }
	if tab.Eval(ctx, `({T: document.title, U: location.href})`, &w) != nil {
		return ""
	}
	return fmt.Sprintf(" Now on %q (%s).", w.T, w.U)
}

// browserTools run the browser tools; images come back as PNG/JPEG parts.
func (t *Tools) browserTool(ctx context.Context, name string, a args) ([]part, error) {
	b := t.Browser
	if b == nil {
		return nil, errors.New("the browser isn't on for this worker")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	tab, err := b.page(ctx)
	if err != nil {
		return nil, err
	}
	text := func(s string) []part { return []part{{Text: s}} }
	switch name {
	case "browser_open":
		u, err := webURL(a.URL)
		if err != nil {
			return nil, err
		}
		if err := tab.Navigate(ctx, u.String()); err != nil {
			return nil, err
		}
		out, err := b.read(ctx, tab, 0, 6000, false)
		return text(out), err
	case "browser_read":
		out, err := b.read(ctx, tab, a.Start, a.Chars, a.Media)
		return text(out), err
	case "browser_click":
		x, y, err := b.point(ctx, tab, a)
		if err != nil {
			return nil, err
		}
		if err := tab.Click(ctx, x, y, a.Count); err != nil {
			return nil, err
		}
		tab.Settle(ctx, 8*time.Second)
		return text("Clicked." + where(ctx, tab) + " Read the page to see what changed."), nil
	case "browser_type":
		if a.Ref > 0 {
			x, y, err := at(ctx, tab, a.Ref)
			if err != nil {
				return nil, err
			}
			if err := tab.Click(ctx, x, y, 1); err != nil {
				return nil, err
			}
			if a.Clear {
				if err := tab.Eval(ctx, fmt.Sprintf(`(() => { const el = document.querySelector('[data-hd-ref="%d"]'); if (el && 'value' in el) { el.value = ''; el.dispatchEvent(new Event('input', {bubbles: true})); } })()`, a.Ref), nil); err != nil {
					return nil, err
				}
			}
		}
		if err := tab.Type(ctx, a.Text); err != nil {
			return nil, err
		}
		done := "Typed."
		if a.Submit {
			if err := tab.Key(ctx, "enter"); err != nil {
				return nil, err
			}
			tab.Settle(ctx, 10*time.Second)
			done = "Typed and pressed Enter." + where(ctx, tab)
		}
		return text(done), nil
	case "browser_key":
		if err := tab.Key(ctx, a.Keys); err != nil {
			return nil, err
		}
		tab.Settle(ctx, 5*time.Second)
		return text("Pressed " + a.Keys + "." + where(ctx, tab)), nil
	case "browser_scroll":
		pages := a.Pages
		if pages == 0 {
			pages = 1
		}
		if err := tab.Eval(ctx, fmt.Sprintf("window.scrollBy(0, innerHeight * %g)", pages*0.9), nil); err != nil {
			return nil, err
		}
		time.Sleep(500 * time.Millisecond) // pictures that load as they come into view
		return text(fmt.Sprintf("Scrolled %g screen(s).", pages)), nil
	case "browser_back":
		if err := tab.Eval(ctx, "history.back()", nil); err != nil {
			return nil, err
		}
		tab.Settle(ctx, 8*time.Second)
		return text("Went back." + where(ctx, tab)), nil
	case "browser_screenshot":
		pic, err := tab.Screenshot(ctx, "jpeg", 70)
		if err != nil {
			return nil, err
		}
		return []part{{Image: pic, Mime: "image/jpeg"}, {Text: strings.TrimSpace(where(ctx, tab))}}, nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

// point is where a click goes: a control's middle, or x,y in the viewport.
func (b *Browser) point(ctx context.Context, tab *chrome.Tab, a args) (float64, float64, error) {
	if a.Ref > 0 {
		return at(ctx, tab, a.Ref)
	}
	if a.X == nil || a.Y == nil {
		return 0, 0, errors.New("needs ref (a control's number from browser_read) or x and y (pixels in a screenshot)")
	}
	return *a.X, *a.Y, nil
}

var browserTools = []tool{
	{"browser_open", "Open a page in the browser (with the person's sign-ins) and read it: text and numbered controls.", schema([]string{"url"}, map[string]any{
		"url": prop("string", "The page's address."),
	})},
	{"browser_read", "Read the browser's page again: its text, numbered controls, and with media its pictures and videos.", schema(nil, map[string]any{
		"start": prop("integer", "Where to start in the text."),
		"chars": prop("integer", "How much text (8000 by default)."),
		"media": prop("boolean", "Also list the pictures, videos and sound on the page (download them with download)."),
	})},
	{"browser_click", "Click a control by its number from browser_read, or a point in a screenshot.", schema(nil, map[string]any{
		"ref":   prop("integer", "The control's number."),
		"x":     prop("number", "Pixels from the left of a screenshot."),
		"y":     prop("number", "Pixels from the top of a screenshot."),
		"count": prop("integer", "2 for a double click."),
	})},
	{"browser_type", "Type into a field (by its number) or wherever the cursor is.", schema([]string{"text"}, map[string]any{
		"ref":    prop("integer", "The field's number from browser_read; leave out to type where the cursor is."),
		"text":   prop("string", "What to type."),
		"clear":  prop("boolean", "Empty the field first."),
		"submit": prop("boolean", "Press Enter after, such as to search."),
	})},
	{"browser_key", "Press keys: enter, tab, escape, backspace, up, down, pagedown, or a chord such as ctrl+a.", schema([]string{"keys"}, map[string]any{
		"keys": prop("string", "Space-separated, such as \"down down enter\"."),
	})},
	{"browser_scroll", "Scroll the page by screens (negative goes up). Pictures that load as you scroll appear.", schema(nil, map[string]any{
		"pages": prop("number", "Screens to scroll, 1 by default."),
	})},
	{"browser_back", "Go back a page.", schema(nil, map[string]any{})},
	{"browser_screenshot", "A picture of what the browser shows, for pages that are more picture than text.", schema(nil, map[string]any{})},
}

// BrowserInstructions are added to the server's instructions when the browser is on.
const BrowserInstructions = " The browser_* tools drive a real browser that keeps the person's sign-ins: use it for pages fetch can't " +
	"read (ones that need a sign-in or draw themselves with JavaScript), to search Google or YouTube like a person, and to find " +
	"pictures and videos to download (browser_read with media: true). Act by the numbers browser_read gives, and read again after " +
	"each step that changes the page. Before anything that sends, posts, buys, pays, deletes or accepts terms, stop and ask the person."

// browserCommand is `office-web browser …`: the machine's office browser.
func browserCommand(argv []string, dataDir string, stdout, stderr io.Writer) int {
	s := chrome.Load(dataDir)
	usage := func() int {
		fmt.Fprintln(stderr, "usage: office-web browser on | off | status | app <"+strings.Join(chrome.Apps, "|")+"|path|auto> | window on|off | cookies <browser> [site …] | quit")
		return 2
	}
	if len(argv) == 0 {
		return usage()
	}
	switch argv[0] {
	case "on", "off":
		s.On = argv[0] == "on"
	case "app":
		if len(argv) < 2 {
			return usage()
		}
		s.App = argv[1]
		if s.App == "auto" {
			s.App = ""
		}
		if _, err := chrome.Find(s.App); err != nil {
			fmt.Fprintln(stderr, "office-web:", err)
			return 1
		}
	case "window":
		if len(argv) < 2 || (argv[1] != "on" && argv[1] != "off") {
			return usage()
		}
		s.Window = argv[1] == "on"
	case "cookies":
		if len(argv) < 2 {
			fmt.Fprintln(stderr, "usage: office-web browser cookies <"+strings.Join(Browsers, "|")+">[:profile] [site …]")
			return 2
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		sites := SplitSites(strings.Join(argv[2:], " "))
		n, err := (&Tools{}).ImportCookies(ctx, dataDir, argv[1], sites)
		if err != nil {
			fmt.Fprintln(stderr, "office-web:", err)
			return 1
		}
		fmt.Fprintf(stdout, "Brought %d cookie%s from %s into the office's browser.\n", n, map[bool]string{true: "", false: "s"}[n == 1], argv[1])
		return 0
	case "quit":
		if err := chrome.Quit(context.Background(), dataDir); err != nil {
			fmt.Fprintln(stderr, "office-web:", err)
			return 1
		}
		fmt.Fprintln(stdout, "The office's browser is closed; the next browser tool starts it again.")
		return 0
	case "status":
	default:
		return usage()
	}
	if argv[0] != "status" {
		if err := chrome.Save(dataDir, s); err != nil {
			fmt.Fprintln(stderr, "office-web:", err)
			return 1
		}
	}
	state, shown := "off", "out of sight (see it in the harness)"
	if s.On {
		state = "on"
	}
	if s.Window {
		shown = "in a window of its own"
	}
	exe, err := chrome.Find(s.App)
	if err != nil {
		exe = err.Error()
	}
	running := "not running"
	if _, ok := chrome.Endpoint(context.Background(), dataDir); ok {
		running = "running"
	}
	fmt.Fprintf(stdout, "Browser tools: %s (the machine owner's new workers)\nBrowser: %s\nShown: %s\nProfile: %s (%s)\n", state, exe, shown, chrome.Profile(dataDir), running)
	return 0
}
