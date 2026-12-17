package webtools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	// pageMax is the most of a page that's read: enough for any article, not a whole download.
	pageMax = 5 << 20
	// TextChars is how much of a page's text one fetch hands back unless asked for more.
	TextChars = 12000
	mediaMax  = 60
)

// Page is what fetch found at a URL.
type Page struct {
	URL   string
	Title string
	Text  string
	// Media are the pictures, videos and sound files on it, when asked for.
	Media []Media
	// Note says what it is when it isn't a page to read (a picture, a PDF…).
	Note string
}

// Media is a picture, video or sound on a page.
type Media struct {
	Kind, URL, Alt string
}

// Fetch reads a page: its text as Markdown-ish lines, and with media its pictures and videos.
// A YouTube video is read by its title, channel, description and captions instead.
func (t *Tools) Fetch(ctx context.Context, raw string, media bool) (Page, error) {
	u, err := webURL(raw)
	if err != nil {
		return Page{}, err
	}
	if isYouTubeVideo(u) {
		if p, err := t.video(ctx, u.String()); err == nil || !errors.Is(err, errNoYtDlp) {
			return p, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,th;q=0.8")
	res, err := t.client().Do(req)
	if err != nil {
		return Page{}, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return Page{}, fmt.Errorf("%s answered %s", u.Host, res.Status)
	}
	page := Page{URL: res.Request.URL.String()}
	ctype, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	body, err := io.ReadAll(io.LimitReader(res.Body, pageMax))
	if err != nil {
		return Page{}, err
	}
	if ctype == "" || ctype == "application/octet-stream" {
		ctype, _, _ = mime.ParseMediaType(http.DetectContentType(body))
	}
	switch {
	case ctype == "text/html" || ctype == "application/xhtml+xml":
		doc, err := html.Parse(strings.NewReader(string(body)))
		if err != nil {
			return Page{}, err
		}
		page.Title, page.Text = pageText(doc, res.Request.URL)
		if media {
			page.Media = pageMedia(doc, res.Request.URL)
		}
	case strings.HasPrefix(ctype, "text/") || strings.HasSuffix(ctype, "json") || strings.HasSuffix(ctype, "xml"):
		page.Text = string(body)
	default:
		size := res.ContentLength
		if size < 0 {
			size = int64(len(body))
		}
		page.Note = fmt.Sprintf("This is a %s file (%s), not a page to read. Save it with download.", ctype, sizeText(size))
	}
	return page, nil
}

// webURL is raw as an http(s) URL.
func webURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%q isn't a web address", raw)
	}
	return u, nil
}

// skipped are elements whose text is never the page's content.
var skipped = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Svg: true, atom.Template: true,
	atom.Iframe: true, atom.Head: true, atom.Nav: true, atom.Footer: true, atom.Aside: true, atom.Form: true, atom.Button: true, atom.Select: true}

// pageText is a page's title and its readable text. The page's <main> or largest <article> when it
// has one, else its body without the menus around it.
func pageText(doc *html.Node, base *url.URL) (title, body string) {
	var root *html.Node
	best := 0
	find(doc, func(n *html.Node) bool {
		switch n.DataAtom {
		case atom.Title:
			if title == "" {
				title = squash(text(n))
			}
		case atom.Main:
			root, best = n, 1<<30
		case atom.Article:
			if l := len(text(n)); l > best {
				root, best = n, l
			}
		}
		return true
	})
	if root == nil {
		find(doc, func(n *html.Node) bool {
			if n.DataAtom == atom.Body {
				root = n
			}
			return root == nil
		})
	}
	if root == nil {
		root = doc
	}
	w := &writer{base: base}
	w.node(root)
	return title, strings.TrimSpace(w.out.String())
}

// writer writes a page's text as Markdown-ish lines: headings, list items, links, code.
type writer struct {
	base *url.URL
	out  strings.Builder
	line strings.Builder
	pre  int
}

func (w *writer) flush(blank bool) {
	if s := strings.TrimSpace(w.line.String()); s != "" {
		w.out.WriteString(s + "\n")
		if blank {
			w.out.WriteString("\n")
		}
	}
	w.line.Reset()
}

func (w *writer) words(s string) {
	if w.pre > 0 {
		w.line.WriteString(s)
		return
	}
	if s = squash(s); s == "" {
		return
	}
	if l := w.line.String(); l != "" && !strings.HasSuffix(l, " ") && !strings.HasSuffix(l, "(") {
		w.line.WriteString(" ")
	}
	w.line.WriteString(s)
}

func (w *writer) children(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.node(c)
	}
}

func (w *writer) node(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		w.words(n.Data)
		return
	case html.ElementNode:
	default:
		w.children(n)
		return
	}
	// Code highlighters wrap names in buttons for their hover cards; outside code a button is chrome.
	if skipped[n.DataAtom] && !(w.pre > 0 && n.DataAtom == atom.Button) {
		return
	}
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		w.flush(true)
		w.line.WriteString(strings.Repeat("#", int(n.Data[1]-'0')) + " ")
		w.children(n)
		w.flush(true)
	case atom.P, atom.Div, atom.Section, atom.Article, atom.Main, atom.Blockquote, atom.Figure, atom.Figcaption, atom.Dd, atom.Dt, atom.Table, atom.Ul, atom.Ol:
		w.flush(n.DataAtom != atom.Div)
		w.children(n)
		w.flush(n.DataAtom == atom.P || n.DataAtom == atom.Blockquote || n.DataAtom == atom.Table)
	case atom.Li:
		w.flush(false)
		w.line.WriteString("- ")
		w.children(n)
		w.flush(false)
	case atom.Tr:
		w.flush(false)
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom == atom.Td || c.DataAtom == atom.Th {
				if w.line.Len() > 0 {
					w.line.WriteString(" | ")
				}
				w.words(text(c))
			}
		}
		w.flush(false)
	case atom.Br:
		w.flush(false)
	case atom.Pre:
		w.flush(true)
		w.pre++
		w.out.WriteString("```\n")
		w.children(n)
		w.out.WriteString(strings.TrimRight(w.line.String(), "\n") + "\n```\n\n")
		w.line.Reset()
		w.pre--
	case atom.A:
		href := link(w.base, attr(n, "href"))
		label := squash(text(n))
		if href == "" || label == "" || w.pre > 0 {
			w.children(n)
			return
		}
		w.words("[" + label + "](" + href + ")")
	case atom.Img:
		if alt := squash(attr(n, "alt")); alt != "" {
			w.words("[image: " + alt + "]")
		}
	default:
		w.children(n)
	}
}

// link is href made whole against base; "" for an in-page or script link.
func link(base *url.URL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(strings.ToLower(href), "javascript:") {
		return ""
	}
	u, err := base.Parse(href)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

// find calls f on n and everything under it, depth first, while f says to go on.
func find(n *html.Node, f func(*html.Node) bool) bool {
	if n.Type == html.ElementNode && !f(n) {
		return false
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !find(c, f) {
			return false
		}
	}
	return true
}

var mediaExt = map[string]string{".jpg": "image", ".jpeg": "image", ".png": "image", ".gif": "image", ".webp": "image", ".avif": "image", ".svg": "image",
	".mp4": "video", ".webm": "video", ".mov": "video", ".m4v": "video", ".mp3": "audio", ".m4a": "audio", ".ogg": "audio", ".wav": "audio", ".flac": "audio"}

// pageMedia are the pictures, videos and sound files a page shows or links to, the share picture
// first, the biggest size of each srcset.
func pageMedia(doc *html.Node, base *url.URL) []Media {
	var out []Media
	seen := map[string]bool{}
	add := func(kind, raw, alt string) {
		u := link(base, raw)
		if u == "" || seen[u] || len(out) >= mediaMax {
			return
		}
		seen[u] = true
		out = append(out, Media{kind, u, squash(alt)})
	}
	find(doc, func(n *html.Node) bool {
		if n.DataAtom == atom.Meta {
			if p := attr(n, "property") + attr(n, "name"); p == "og:image" || p == "twitter:image" {
				add("image", attr(n, "content"), "share picture")
			} else if p == "og:video" || p == "og:video:url" {
				add("video", attr(n, "content"), "share video")
			}
		}
		return true
	})
	find(doc, func(n *html.Node) bool {
		switch n.DataAtom {
		case atom.Img:
			src := attr(n, "src")
			if s := biggest(attr(n, "srcset")); s != "" {
				src = s
			} else if src == "" || strings.HasPrefix(src, "data:") {
				src = attr(n, "data-src")
			}
			add("image", src, attr(n, "alt"))
		case atom.Video, atom.Audio:
			add(n.Data, attr(n, "src"), attr(n, "title"))
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.DataAtom == atom.Source {
					add(n.Data, attr(c, "src"), attr(n, "title"))
				}
			}
		case atom.A:
			if u, err := url.Parse(attr(n, "href")); err == nil {
				path := strings.ToLower(u.Path)
				if i := strings.LastIndex(path, "."); i >= 0 {
					if kind, ok := mediaExt[path[i:]]; ok {
						add(kind, attr(n, "href"), text(n))
					}
				}
			}
		}
		return true
	})
	return out
}

// biggest is the largest candidate in a srcset: the last, as sites list them smallest first.
func biggest(srcset string) string {
	parts := strings.Split(srcset, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if f := strings.Fields(parts[i]); len(f) > 0 && !strings.HasPrefix(f[0], "data:") {
			return f[0]
		}
	}
	return ""
}

// formatPage is the fetch tool's answer: the text from start, at most chars of it.
func formatPage(p Page, start, chars int) string {
	var b strings.Builder
	if p.Title != "" {
		fmt.Fprintf(&b, "# %s\n", p.Title)
	}
	fmt.Fprintf(&b, "URL: %s\n\n", p.URL)
	if p.Note != "" {
		b.WriteString(p.Note + "\n")
		return b.String()
	}
	if chars <= 0 {
		chars = TextChars
	}
	runes := []rune(p.Text)
	start = min(max(start, 0), len(runes))
	end := min(start+chars, len(runes))
	if len(runes) == 0 {
		b.WriteString("(No readable text: the page may draw itself with JavaScript.)\n")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		fmt.Fprintf(&b, "\n\n[%d more characters: fetch again with start=%d]\n", len(runes)-end, end)
	}
	if len(p.Media) > 0 {
		b.WriteString("\n\n## Pictures, videos and sound on the page\n")
		for _, m := range p.Media {
			if m.Alt != "" {
				fmt.Fprintf(&b, "- %s: %s (%s)\n", m.Kind, m.URL, m.Alt)
			} else {
				fmt.Fprintf(&b, "- %s: %s\n", m.Kind, m.URL)
			}
		}
	}
	return b.String()
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
