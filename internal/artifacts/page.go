package artifacts

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
)

// Sandbox is the Content-Security-Policy every artifact is served with: its scripts, forms and
// pop-ups run, but in an opaque origin of their own (no allow-same-origin), so nothing in it can read
// the office's cookies, storage or API, whoever wrote it.
const Sandbox = "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads allow-pointer-lock"

// Serve answers with an artifact's page: HTML as it was published, Markdown laid out as a document.
// framed says only the office's own pages may frame it (the private view); download hands it over as
// a file instead.
func Serve(w http.ResponseWriter, a Artifact, body []byte, framed, download bool) {
	page := body
	if a.Kind == Markdown {
		page = Document(a.Title, body)
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	csp := Sandbox
	if framed {
		csp += "; frame-ancestors 'self'"
	}
	h.Set("Content-Security-Policy", csp)
	if download {
		name := fileName(a.Title) + ".html"
		h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiName(name), url.PathEscape(name)))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page)
}

var md = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Footnote), goldmark.WithParserOptions(parser.WithAutoHeadingID()))

// Document is a Markdown artifact laid out as a page of its own: raw HTML in it is left out (goldmark's
// default), and it follows the reader's light or dark setting.
func Document(title string, src []byte) []byte {
	var body bytes.Buffer
	if err := md.Convert(src, &body); err != nil {
		body.Reset()
		body.WriteString("<pre>" + html.EscapeString(string(src)) + "</pre>")
	}
	var out bytes.Buffer
	out.WriteString("<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">")
	out.WriteString("<title>" + html.EscapeString(title) + "</title><style>" + documentCSS + "</style></head><body><main>")
	out.Write(body.Bytes())
	out.WriteString("</main></body></html>\n")
	return out.Bytes()
}

const documentCSS = `:root{color-scheme:light dark;--fg:#1f2328;--muted:#59636e;--bg:#fff;--line:#d1d9e0;--soft:#f6f8fa;--accent:#0969da}
@media (prefers-color-scheme:dark){:root{--fg:#e6edf3;--muted:#9198a1;--bg:#0d1117;--line:#3d444d;--soft:#151b23;--accent:#4493f8}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI","Noto Sans Thai","Noto Sans",Helvetica,Arial,sans-serif}
main{max-width:860px;margin:0 auto;padding:48px 28px 80px}
h1,h2,h3,h4{line-height:1.25;margin:1.6em 0 .6em;font-weight:650}h1{font-size:2em;margin-top:0;padding-bottom:.3em;border-bottom:1px solid var(--line)}
h2{font-size:1.45em;padding-bottom:.25em;border-bottom:1px solid var(--line)}h3{font-size:1.2em}
p,ul,ol,table,pre,blockquote{margin:0 0 1em}a{color:var(--accent)}img{max-width:100%;border-radius:6px}
code{font:.88em ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;background:var(--soft);padding:.15em .35em;border-radius:5px}
pre{background:var(--soft);border:1px solid var(--line);border-radius:8px;padding:14px 16px;overflow:auto}pre code{background:none;padding:0}
blockquote{border-left:4px solid var(--line);color:var(--muted);padding:0 1em;margin-left:0}
table{border-collapse:collapse;display:block;overflow:auto}th,td{border:1px solid var(--line);padding:6px 12px}th{background:var(--soft);text-align:left}
hr{border:0;border-top:1px solid var(--line);margin:2em 0}li+li{margin-top:.25em}li:has(>input[type=checkbox]){list-style:none;margin-left:-1.3em}input[type=checkbox]{margin-right:.4em}`

var unsafeName = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]+`)

// fileName is a title as a file name.
func fileName(title string) string {
	n := strings.Join(strings.Fields(unsafeName.ReplaceAllString(title, " ")), " ")
	if n == "" {
		return "artifact"
	}
	if r := []rune(n); len(r) > 80 {
		n = string(r[:80])
	}
	return n
}

// asciiName is the file name for browsers that don't read filename*.
func asciiName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 0x80 && r != '"' && r != '\\' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
