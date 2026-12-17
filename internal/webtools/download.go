package webtools

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// fileMax is the biggest file a plain download takes.
const fileMax = 4 << 30

// Request is what to download.
type Request struct {
	URL string `json:"url"`
	// Kind is auto, file, video, audio or images.
	Kind string `json:"kind"`
	// Dir is where it goes: relative to the worker's folder, "downloads" when empty.
	Dir string `json:"dir"`
	// Name is a file name for a plain file, without or with its extension.
	Name string `json:"name"`
	// Quality is a video's highest height (1080, 720, 480…) or best; 1080 when empty.
	Quality string `json:"quality"`
	// Max is how many items at most from a gallery, a playlist or a page's pictures.
	Max int `json:"max"`
	// Playlist downloads a whole playlist or channel rather than the one video.
	Playlist bool `json:"playlist"`
}

// Hosts whose links are videos (yt-dlp) or picture posts and galleries (gallery-dl). Anything else is
// tried as a plain file first.
var (
	videoHosts   = []string{"youtube.com", "youtu.be", "tiktok.com", "vimeo.com", "dailymotion.com", "twitch.tv", "facebook.com", "fb.watch", "bilibili.com", "soundcloud.com", "nicovideo.jp", "bandcamp.com"}
	galleryHosts = []string{"instagram.com", "pinterest.com", "pin.it", "x.com", "twitter.com", "reddit.com", "redd.it", "tumblr.com", "flickr.com", "deviantart.com", "artstation.com", "imgur.com", "pixiv.net", "bsky.app", "danbooru.donmai.us"}
)

func onHost(u *url.URL, hosts []string) bool {
	h := strings.ToLower(u.Hostname())
	for _, host := range hosts {
		if h == host || strings.HasSuffix(h, "."+host) {
			return true
		}
	}
	return false
}

// Download saves what req points at and returns the files it wrote.
func (t *Tools) Download(ctx context.Context, req Request) ([]string, error) {
	u, err := webURL(req.URL)
	if err != nil {
		return nil, err
	}
	dir := req.Dir
	if dir == "" {
		dir = "downloads"
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(t.Dir, dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if req.Max <= 0 {
		req.Max = 20
	}
	req.Max = min(req.Max, 200)
	switch strings.ToLower(req.Kind) {
	case "video", "audio":
		return t.ytdlp(ctx, u.String(), dir, req)
	case "images":
		if onHost(u, galleryHosts) || !isPageURL(u) {
			if files, err := t.gallery(ctx, u.String(), dir, req.Max); err == nil || !errors.Is(err, errUnsupported) {
				return files, err
			}
		}
		return t.pageImages(ctx, u.String(), dir, req.Max)
	case "file":
		f, err := t.file(ctx, u.String(), dir, req.Name, false)
		return []string{f}, err
	case "", "auto":
	default:
		return nil, errors.New("kind is auto, file, video, audio or images")
	}
	switch {
	case onHost(u, videoHosts):
		return t.ytdlp(ctx, u.String(), dir, req)
	case onHost(u, galleryHosts):
		files, err := t.gallery(ctx, u.String(), dir, req.Max)
		if errors.Is(err, errUnsupported) || errors.Is(err, errNoGallery) {
			return t.ytdlp(ctx, u.String(), dir, req)
		}
		return files, err
	}
	f, err := t.file(ctx, u.String(), dir, req.Name, true)
	if !errors.Is(err, errIsPage) {
		return []string{f}, err
	}
	// A page, not a file: the video on it, if yt-dlp knows the site.
	files, err := t.ytdlp(ctx, u.String(), dir, req)
	if errors.Is(err, errUnsupported) || errors.Is(err, errNoYtDlp) {
		return nil, errors.New("that's a web page with no video yt-dlp can find: use fetch with media: true to list its pictures and videos and download those, or kind: images for all its pictures")
	}
	return files, err
}

// isPageURL is whether u looks like a page rather than a file (no media extension).
func isPageURL(u *url.URL) bool {
	_, media := mediaExt[strings.ToLower(path.Ext(u.Path))]
	return !media
}

var (
	errIsPage      = errors.New("that's a web page, not a file")
	errUnsupported = errors.New("unsupported site")
	errNoGallery   = errors.New("gallery-dl isn't installed: the person can install it in Hive Deck's Settings › Setup (or run `agent-office deps install gallery-dl`); it downloads pictures from Instagram, Pinterest, X, Reddit and many more")
)

// file downloads one file, judging it by its first bytes rather than its name or what the server
// says it is, so a saved error page can't pass as a picture (an idea from Aetox's media_fetch).
// A page is refused with errIsPage when probing.
func (t *Tools) file(ctx context.Context, link, dir, name string, probing bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	client := *t.client()
	client.Timeout = 0 // a big file takes as long as it takes; ctx bounds it
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return "", fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	if res.ContentLength > fileMax {
		return "", fmt.Errorf("it's %s, more than the %s a plain download takes", sizeText(res.ContentLength), sizeText(fileMax))
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(res.Body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	head = head[:n]
	kind, ext := sniff(head)
	if kind == "page" {
		if probing {
			return "", errIsPage
		}
		return "", errors.New("the address gave a web page, not a file: open it with fetch to find the file's own address")
	}
	if name == "" {
		if _, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err == nil {
			name = params["filename"]
		}
	}
	if name == "" {
		name = path.Base(res.Request.URL.Path)
	}
	name = safeName(name)
	if ext != "" && !strings.EqualFold(filepath.Ext(name), ext) && !(ext == ".jpg" && strings.EqualFold(filepath.Ext(name), ".jpeg")) {
		name = strings.TrimSuffix(name, filepath.Ext(name)) + ext
	}
	file, err := create(dir, name)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(file, io.MultiReader(bytes.NewReader(head), io.LimitReader(res.Body, fileMax)))
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// sniff says what a file is from its first bytes: page, or a file with the extension it should have
// ("" when it can't tell, such as a zip or a document).
func sniff(head []byte) (kind, ext string) {
	switch {
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		switch brand := string(head[8:12]); {
		case brand == "avif" || brand == "avis":
			return "image", ".avif"
		case brand == "heic" || brand == "heix" || brand == "mif1":
			return "image", ".heic"
		case brand == "qt  ":
			return "video", ".mov"
		case strings.HasPrefix(brand, "M4A"):
			return "audio", ".m4a"
		}
		return "video", ".mp4"
	case bytes.Contains(bytes.ToLower(head), []byte("<svg")):
		return "image", ".svg"
	}
	ctype, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	exts := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp", "image/bmp": ".bmp",
		"image/x-icon": ".ico", "video/webm": ".webm", "video/avi": ".avi", "audio/mpeg": ".mp3", "audio/wave": ".wav", "audio/ogg": ".ogg",
		"application/ogg": ".ogg", "audio/aiff": ".aiff", "application/pdf": ".pdf", "application/zip": ".zip", "application/x-gzip": ".gz"}
	switch {
	case ctype == "text/html":
		return "page", ""
	case exts[ctype] != "":
		return strings.SplitN(ctype, "/", 2)[0], exts[ctype]
	}
	return "file", ""
}

var unsafeName = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]+`)

func safeName(name string) string {
	if decoded, err := url.PathUnescape(name); err == nil {
		name = decoded
	}
	name = strings.TrimSpace(unsafeName.ReplaceAllString(name, "_"))
	name = strings.TrimLeft(name, ".")
	if r := []rune(name); len(r) > 120 {
		name = string(r[len(r)-120:])
	}
	if name == "" || name == "_" {
		name = "download"
	}
	return name
}

// create makes a new file named name in dir, adding " (2)", " (3)"… rather than overwriting one.
func create(dir, name string) (*os.File, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		try := name
		if i > 1 {
			try = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		f, err := os.OpenFile(filepath.Join(dir, try), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if !errors.Is(err, os.ErrExist) {
			return f, err
		}
	}
	return nil, errors.New("too many files named " + name)
}

// ytdlp downloads a video (or its sound) with yt-dlp, mp4 at the asked height or lower.
func (t *Tools) ytdlp(ctx context.Context, link, dir string, req Request) ([]string, error) {
	bin, err := t.look("yt-dlp")
	if err != nil {
		return nil, fmt.Errorf("%w: the person can install it, and ffmpeg to join video and sound, in Hive Deck's Settings › Setup (or run `agent-office deps install yt-dlp ffmpeg`)", errNoYtDlp)
	}
	args := []string{"-P", dir, "-o", "%(title).90B [%(id)s].%(ext)s", "--print", "after_move:filepath", "--no-simulate", "--no-progress", "--no-warnings", "--no-mtime"}
	if req.Playlist {
		args = append(args, "--yes-playlist", "--playlist-end", fmt.Sprint(req.Max))
	} else {
		args = append(args, "--no-playlist")
	}
	if strings.ToLower(req.Kind) == "audio" {
		args = append(args, "-x", "--audio-format", "mp3")
	} else {
		q := strings.TrimSuffix(strings.ToLower(req.Quality), "p")
		if q == "" {
			q = "1080"
		}
		if q == "best" {
			args = append(args, "-S", "ext:mp4:m4a")
		} else if isDigits(q) {
			args = append(args, "-S", "res:"+q+",ext:mp4:m4a")
		} else {
			return nil, errors.New("quality is a height such as 1080, 720 or 480, or best")
		}
		args = append(args, "--merge-output-format", "mp4")
	}
	args = append(append(args, t.cookieArgs()...), "--", link)
	files, stderr, err := run(ctx, bin, args, nil)
	if err != nil {
		if strings.Contains(stderr, "Unsupported URL") {
			return nil, errUnsupported
		}
		return files, fmt.Errorf("yt-dlp: %s", lastLine(stderr, err))
	}
	return files, nil
}

// gallery downloads a post's or gallery's pictures (and videos) with gallery-dl.
func (t *Tools) gallery(ctx context.Context, link, dir string, max int) ([]string, error) {
	bin, err := t.look("gallery-dl")
	if err != nil {
		return nil, errNoGallery
	}
	args := append([]string{"-D", dir, "--range", fmt.Sprintf("1-%d", max)}, t.cookieArgs()...)
	files, stderr, err := run(ctx, bin, append(args, "--", link), func(line string) (string, bool) {
		// It prints each file it saved, and "# path" for one it already had.
		return strings.TrimPrefix(line, "# "), line != ""
	})
	if strings.Contains(stderr, "Unsupported URL") || (err == nil && len(files) == 0 && strings.Contains(stderr, "No suitable extractor")) {
		return nil, errUnsupported
	}
	if err != nil {
		return files, fmt.Errorf("gallery-dl: %s", lastLine(stderr, err))
	}
	return files, nil
}

// pageImages downloads the pictures a page shows, largest size of each, skipping icons too small to
// be anything.
func (t *Tools) pageImages(ctx context.Context, link, dir string, max int) ([]string, error) {
	page, err := t.Fetch(ctx, link, true)
	if err != nil {
		return nil, err
	}
	var files []string
	var last error
	for _, m := range page.Media {
		if m.Kind != "image" || len(files) >= max {
			continue
		}
		f, err := t.file(ctx, m.URL, dir, "", false)
		if err != nil {
			last = err
			continue
		}
		if info, err := os.Stat(f); err == nil && info.Size() < 4<<10 && !strings.HasSuffix(f, ".svg") {
			os.Remove(f)
			continue
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		if last != nil {
			return nil, fmt.Errorf("found no pictures it could save: %v", last)
		}
		return nil, errors.New("found no pictures on that page (it may draw them with JavaScript)")
	}
	return files, nil
}

// run runs a downloader and collects the files it printed, one path per line on stdout.
func run(ctx context.Context, bin string, args []string, parse func(string) (string, bool)) (files []string, stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if parse != nil {
			var ok bool
			if line, ok = parse(line); !ok {
				continue
			}
		}
		if line != "" && filepath.IsAbs(line) {
			files = append(files, line)
		}
	}
	err = cmd.Wait()
	return files, errBuf.String(), err
}
