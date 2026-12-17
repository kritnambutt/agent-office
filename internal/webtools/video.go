package webtools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A video page read as what it is: a title, a channel, a description and its words. The page itself
// is an empty shell its scripts fill in, so fetching its HTML gives an agent nothing. Captions,
// never transcription: a video without them says so rather than being downloaded and listened to
// (Aetox reads YouTube the same way).

var errNoYtDlp = errors.New("yt-dlp isn't installed")

// isYouTubeVideo is whether u is one YouTube video, not a channel, playlist or search.
func isYouTubeVideo(u *url.URL) bool {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	host = strings.TrimPrefix(host, "m.")
	switch host {
	case "youtu.be":
		return len(strings.Trim(u.Path, "/")) > 0
	case "youtube.com", "music.youtube.com":
		return (u.Path == "/watch" && u.Query().Get("v") != "") || strings.HasPrefix(u.Path, "/shorts/") || strings.HasPrefix(u.Path, "/live/")
	}
	return false
}

// videoInfo is the part of yt-dlp's JSON worth reading.
type videoInfo struct {
	Title       string                    `json:"title"`
	Channel     string                    `json:"channel"`
	Uploader    string                    `json:"uploader"`
	Duration    float64                   `json:"duration"`
	UploadDate  string                    `json:"upload_date"`
	ViewCount   int64                     `json:"view_count"`
	Description string                    `json:"description"`
	Language    string                    `json:"language"`
	WebpageURL  string                    `json:"webpage_url"`
	Subtitles   map[string][]captionTrack `json:"subtitles"`
	Automatic   map[string][]captionTrack `json:"automatic_captions"`
}

type captionTrack struct {
	Ext string `json:"ext"`
	URL string `json:"url"`
}

// video reads a video page through yt-dlp: its details, and the captions in its own language (or
// English, or Thai), people's captions before machine ones.
func (t *Tools) video(ctx context.Context, link string) (Page, error) {
	ytdlp, err := t.look("yt-dlp")
	if err != nil {
		return Page{}, errNoYtDlp
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	args := append([]string{"-J", "--skip-download", "--no-playlist", "--no-warnings"}, t.cookieArgs()...)
	cmd := exec.CommandContext(ctx, ytdlp, append(args, link)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return Page{}, fmt.Errorf("yt-dlp couldn't read the video: %s", lastLine(stderr.String(), err))
	}
	var v videoInfo
	if err := json.Unmarshal(out, &v); err != nil {
		return Page{}, err
	}
	var b strings.Builder
	who := v.Channel
	if who == "" {
		who = v.Uploader
	}
	fmt.Fprintf(&b, "Video by %s", who)
	if v.Duration > 0 {
		fmt.Fprintf(&b, ", %d:%02d long", int(v.Duration)/60, int(v.Duration)%60)
	}
	if len(v.UploadDate) == 8 {
		fmt.Fprintf(&b, ", posted %s-%s-%s", v.UploadDate[:4], v.UploadDate[4:6], v.UploadDate[6:])
	}
	if v.ViewCount > 0 {
		fmt.Fprintf(&b, ", %d views", v.ViewCount)
	}
	b.WriteString(".\n")
	if d := strings.TrimSpace(v.Description); d != "" {
		if r := []rune(d); len(r) > 1500 {
			d = string(r[:1500]) + "…"
		}
		b.WriteString("\n## Description\n" + d + "\n")
	}
	lang, track, auto := pickCaptions(v)
	if track.URL == "" {
		b.WriteString("\nIt has no captions, so its words can't be read. Download it if you need it.\n")
	} else if words, err := t.captions(ctx, track); err != nil {
		fmt.Fprintf(&b, "\nIts captions couldn't be read: %v\n", err)
	} else {
		kind := "captions"
		if auto {
			kind = "automatic captions"
		}
		fmt.Fprintf(&b, "\n## Words (%s, %s)\n%s\n", kind, lang, words)
	}
	page := Page{URL: link, Title: v.Title, Text: b.String()}
	if v.WebpageURL != "" {
		page.URL = v.WebpageURL
	}
	return page, nil
}

// pickCaptions picks the track to read.
func pickCaptions(v videoInfo) (lang string, track captionTrack, auto bool) {
	want := []string{v.Language, "en", "th"}
	for _, set := range []struct {
		tracks map[string][]captionTrack
		auto   bool
	}{{v.Subtitles, false}, {v.Automatic, true}} {
		for _, w := range want {
			if w == "" {
				continue
			}
			for _, l := range sortedKeys(set.tracks) {
				// An automatic track translated from another language is named like en-th; the
				// original is plain or -orig.
				if (l == w || l == w+"-orig" || (!set.auto && strings.HasPrefix(l, w+"-"))) && vtt(set.tracks[l]).URL != "" {
					return l, vtt(set.tracks[l]), set.auto
				}
			}
		}
	}
	for _, l := range sortedKeys(v.Subtitles) {
		if l != "live_chat" && vtt(v.Subtitles[l]).URL != "" {
			return l, vtt(v.Subtitles[l]), false
		}
	}
	return "", captionTrack{}, false
}

func vtt(tracks []captionTrack) captionTrack {
	for _, t := range tracks {
		if t.Ext == "vtt" {
			return t
		}
	}
	return captionTrack{}
}

func sortedKeys(m map[string][]captionTrack) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// captions downloads a WebVTT track and returns its words, without timings or the rolling repeats
// automatic captions are full of.
func (t *Tools) captions(ctx context.Context, track captionTrack) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, track.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := t.client().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("answered %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return "", err
	}
	return vttText(string(body)), nil
}

var vttTag = regexp.MustCompile(`<[^>]*>`)

// vttText is a WebVTT file's words, one caption per line, each line once.
func vttText(s string) string {
	var lines []string
	seen := map[string]bool{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		l = strings.TrimSpace(vttTag.ReplaceAllString(l, ""))
		if l == "" || l == "WEBVTT" || strings.Contains(l, "-->") || strings.HasPrefix(l, "Kind:") || strings.HasPrefix(l, "Language:") || strings.HasPrefix(l, "NOTE") {
			continue
		}
		if isDigits(l) || seen[l] {
			continue
		}
		seen[l] = true
		lines = append(lines, l)
	}
	return strings.Join(lines, "\n")
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// cookieArgs are yt-dlp's and gallery-dl's flag for the chosen browser's cookies.
func (t *Tools) cookieArgs() []string {
	if t.Cookies == "" {
		return nil
	}
	return []string{"--cookies-from-browser", t.Cookies}
}

// lastLine is the last thing a command said on stderr, or its error.
func lastLine(stderr string, err error) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return strings.TrimPrefix(l, "ERROR: ")
	}
	return err.Error()
}
