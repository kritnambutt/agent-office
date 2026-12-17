package webtools

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The shape of DuckDuckGo's plain-HTML results: an ad, then results whose links go through /l/.
const ddgPage = `<html><body><div class="results">
<div class="result results_links result--ad"><a class="result__a" href="https://ad.example/">Buy now</a></div>
<div class="result results_links results_links_deep web-result">
  <h2 class="result__title"><a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgithub.com%2Fyt-dlp%2Fyt-dlp&amp;rut=abc">yt-dlp/<b>yt-dlp</b>: A feature-rich downloader</a></h2>
  <a class="result__snippet" href="//duckduckgo.com/l/?uddg=x">A   command-line audio/video downloader</a>
</div>
<div class="result results_links web-result"><h2><a class="result__a" href="https://pypi.org/project/yt-dlp/">yt-dlp · PyPI</a></h2></div>
</div></body></html>`

func TestSearchReadsDuckDuckGo(t *testing.T) {
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		form = r.PostForm
		w.Write([]byte(ddgPage))
	}))
	defer srv.Close()
	tl := &Tools{SearchURL: srv.URL}
	got, err := tl.Search(context.Background(), "yt-dlp", "th-th", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []Result{
		{"yt-dlp/yt-dlp: A feature-rich downloader", "https://github.com/yt-dlp/yt-dlp", "A command-line audio/video downloader"},
		{"yt-dlp · PyPI", "https://pypi.org/project/yt-dlp/", ""},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v", got)
	}
	if form.Get("q") != "yt-dlp" || form.Get("kl") != "th-th" {
		t.Errorf("form %v", form)
	}
	if out := formatResults("yt-dlp", got); !strings.Contains(out, "1. yt-dlp/yt-dlp") || !strings.Contains(out, "   https://pypi.org/project/yt-dlp/") {
		t.Errorf("formatted:\n%s", out)
	}
}

func TestSearchSaysWhenLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	if _, err := (&Tools{SearchURL: srv.URL}).Search(context.Background(), "x", "", 0); !errors.Is(err, errLimited) {
		t.Fatalf("err %v", err)
	}
}

const page = `<html><head><title>Cars of 2026</title><meta property="og:image" content="/share.jpg"></head><body>
<nav><a href="/">Home</a> <a href="/about">About</a></nav>
<main><h1>Electric cars</h1><p>The <a href="/ev">new EVs</a> are   here.</p>
<ul><li>One</li><li>Two</li></ul>
<img src="/small.jpg" srcset="/small.jpg 400w, /big.jpg 1600w" alt="A red car">
<video src="clip.mp4"></video><a href="/brochure.pdf">PDF</a>
<pre><code>go run .</code></pre>
<script>var x = 1</script></main><footer>© 2026</footer></body></html>`

func TestFetchReadsAPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(page))
	}))
	defer srv.Close()
	p, err := (&Tools{}).Fetch(context.Background(), srv.URL+"/cars", true)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Cars of 2026" {
		t.Errorf("title %q", p.Title)
	}
	want := "# Electric cars\n\nThe [new EVs](" + srv.URL + "/ev) are here.\n\n- One\n- Two\n[image: A red car] [PDF](" + srv.URL + "/brochure.pdf)\n\n```\ngo run .\n```"
	if p.Text != want {
		t.Errorf("text:\n%s\nwant:\n%s", p.Text, want)
	}
	var media []string
	for _, m := range p.Media {
		media = append(media, m.Kind+" "+strings.TrimPrefix(m.URL, srv.URL))
	}
	if strings.Join(media, ",") != "image /share.jpg,image /big.jpg,video /clip.mp4" {
		t.Errorf("media %v", media)
	}
	out := formatPage(p, 0, 10)
	if !strings.Contains(out, "# Electric[") && !strings.Contains(out, "more characters: fetch again with start=10") {
		t.Errorf("paged:\n%s", out)
	}
}

func TestDownloadJudgesFilesByTheirBytes(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 5000))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hero.jpg": // a PNG behind a .jpg name
			w.Write(png)
		case "/fake.jpg": // an error page behind a picture's name
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("<!DOCTYPE html><html><body>Not found</body></html>"))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<html><body><img src="/hero.jpg"><img src="/icon.png"></body></html>`))
		case "/icon.png":
			w.Write([]byte("\x89PNG\r\n\x1a\nsmall"))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	tl := &Tools{Dir: dir, LookPath: func(string) (string, error) { return "", errors.New("none") }}
	ctx := context.Background()

	files, err := tl.Download(ctx, Request{URL: srv.URL + "/hero.jpg"})
	if err != nil || len(files) != 1 || files[0] != filepath.Join(dir, "downloads", "hero.png") {
		t.Fatalf("files %v, %v", files, err)
	}
	files, _ = tl.Download(ctx, Request{URL: srv.URL + "/hero.jpg"})
	if files[0] != filepath.Join(dir, "downloads", "hero (2).png") {
		t.Errorf("second copy %v", files)
	}
	if _, err := tl.Download(ctx, Request{URL: srv.URL + "/fake.jpg", Kind: "file"}); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Errorf("fake picture: %v", err)
	}
	if _, err := tl.Download(ctx, Request{URL: srv.URL + "/page"}); err == nil || !strings.Contains(err.Error(), "fetch with media") {
		t.Errorf("page: %v", err)
	}
	files, err = tl.Download(ctx, Request{URL: srv.URL + "/page", Kind: "images", Dir: "pics"})
	if err != nil || len(files) != 1 || filepath.Base(files[0]) != "hero.png" || filepath.Dir(files[0]) != filepath.Join(dir, "pics") {
		t.Errorf("page pictures %v, %v", files, err)
	}
	if _, err := tl.Download(ctx, Request{URL: "https://www.youtube.com/watch?v=x"}); !errors.Is(err, errNoYtDlp) {
		t.Errorf("no yt-dlp: %v", err)
	}
	if _, err := tl.Download(ctx, Request{URL: "https://www.instagram.com/p/x/", Kind: "images"}); !errors.Is(err, errNoGallery) {
		t.Errorf("no gallery-dl: %v", err)
	}
}

func TestSniff(t *testing.T) {
	for _, c := range []struct{ head, kind, ext string }{
		{"\xff\xd8\xff\xe0", "image", ".jpg"},
		{"\x00\x00\x00\x1cftypavif", "image", ".avif"},
		{"\x00\x00\x00\x18ftypmp42", "video", ".mp4"},
		{"<?xml version=\"1.0\"?><svg xmlns=", "image", ".svg"},
		{"<!doctype html><html>", "page", ""},
		{"%PDF-1.7", "application", ".pdf"},
	} {
		if kind, ext := sniff([]byte(c.head)); kind != c.kind || ext != c.ext {
			t.Errorf("%q: %s %s", c.head, kind, ext)
		}
	}
}

func TestYouTube(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://www.youtube.com/watch?v=abc": true, "https://youtu.be/abc": true, "https://m.youtube.com/shorts/abc": true,
		"https://www.youtube.com/@channel": false, "https://www.youtube.com/playlist?list=x": false, "https://example.com/watch?v=x": false,
	} {
		u, _ := url.Parse(raw)
		if isYouTubeVideo(u) != want {
			t.Errorf("%s: %v", raw, !want)
		}
	}
	vtt := "WEBVTT\nKind: captions\nLanguage: en\n\n00:00:00.000 --> 00:00:02.000\nhello <c>there</c>\n\n00:00:02.000 --> 00:00:04.000\nhello there\nnew line\n"
	if got := vttText(vtt); got != "hello there\nnew line" {
		t.Errorf("vtt %q", got)
	}
	v := videoInfo{Language: "th",
		Subtitles: map[string][]captionTrack{"live_chat": {{Ext: "json", URL: "c"}}},
		Automatic: map[string][]captionTrack{"en-th": {{Ext: "vtt", URL: "tr"}}, "th": {{Ext: "vtt", URL: "orig"}}}}
	if lang, track, auto := pickCaptions(v); lang != "th" || track.URL != "orig" || !auto {
		t.Errorf("picked %s %v %v", lang, track, auto)
	}
}

func TestMCPListsToolsOnlyWhenOn(t *testing.T) {
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if out := HandleMCP([]byte(list), false, &Tools{}); out != `{"id":1,"jsonrpc":"2.0","result":{"tools":[]}}` {
		t.Errorf("off: %s", out)
	}
	out := HandleMCP([]byte(list), true, &Tools{})
	for _, name := range []string{`"search"`, `"fetch"`, `"download"`, `"downloads"`} {
		if !strings.Contains(out, name) {
			t.Errorf("on: no %s in %s", name, out)
		}
	}
	if out := HandleMCP([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"downloads"}}`), true, &Tools{}); !strings.Contains(out, "No downloads yet") {
		t.Errorf("downloads: %s", out)
	}
}

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	if Enabled(dir) || Cookies(dir) != "" {
		t.Fatal("on from the start")
	}
	if SetEnabled(dir, true) != nil || !Enabled(dir) {
		t.Error("on")
	}
	if SetCookies(dir, "Chrome") != nil || Cookies(dir) != "chrome" {
		t.Error("chrome")
	}
	if SetCookies(dir, "netscape") == nil {
		t.Error("took an unknown browser")
	}
	if SetCookies(dir, "off") != nil || Cookies(dir) != "" {
		t.Error("off")
	}
	if _, err := os.Stat(filepath.Join(dir, "custom", cookiesFile)); !errors.Is(err, os.ErrNotExist) {
		t.Error("left the file")
	}
}
