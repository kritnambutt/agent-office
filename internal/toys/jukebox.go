package toys

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

type savedJukebox struct {
	On    bool   `json:"on"`
	Track string `json:"track"`
	URL   string `json:"url,omitempty"`
	By    string `json:"by,omitempty"`
	// When the track started, on this machine's clock (ms).
	StartedAt float64 `json:"startedAt"`
}

// Jukebox is the lounge jukebox on one floor, saved in jukebox.json. It only says what's on and
// since when; every browser plays it for itself, from the same point. The office's lock guards it.
type Jukebox struct {
	s    savedJukebox
	file string
	now  func() time.Time
}

func ms(t time.Time) float64 { return float64(t.UnixMilli()) }

func OpenJukebox(dataDir string, now func() time.Time) *Jukebox {
	if now == nil {
		now = time.Now
	}
	j := &Jukebox{s: savedJukebox{Track: shared.FirstTune, StartedAt: ms(now())}, file: filepath.Join(dataDir, "jukebox.json"), now: now}
	j.load()
	return j
}

func tuneTitle(id string) (string, bool) {
	for _, t := range shared.JukeboxTunes {
		if t[0] == id {
			return t[1], true
		}
	}
	return "", false
}

// State is what's on.
func (j *Jukebox) State() protocol.JukeboxState {
	st := protocol.JukeboxState{On: j.s.On, Track: j.s.Track, StartedAt: j.s.StartedAt, Elapsed: max(0, ms(j.now())-j.s.StartedAt)}
	if j.s.URL != "" && j.s.Track == shared.JukeboxStream {
		u := j.s.URL
		st.Url = &u
	}
	if j.s.By != "" {
		by := j.s.By
		st.By = &by
	}
	return st
}

// Title is what's on, for toasts: "Rainy Window", or where a stream comes from.
func (j *Jukebox) Title() string { return TrackTitle(j.s.Track, j.s.URL) }

// Play puts on a tune, a stream, or (with neither) whatever it had. It says whether anything
// changed, or why it can't.
func (j *Jukebox) Play(track, streamURL any, by string) (bool, string) {
	if s, isStr := streamURL.(string); streamURL != nil && !(isStr && s == "") {
		u, why := CheckStreamURL(streamURL)
		if why != "" {
			return false, why
		}
		j.set(savedJukebox{On: true, Track: shared.JukeboxStream, URL: u, By: by})
	} else if track != nil {
		id, ok := track.(string)
		if _, known := tuneTitle(id); !ok || !known {
			return false, "The jukebox doesn't have that one"
		}
		j.set(savedJukebox{On: true, Track: id, By: by})
	} else {
		if j.s.On {
			return false, ""
		}
		s := j.s
		s.On, s.By = true, by
		j.set(s)
	}
	return true, ""
}

// Skip is on to the next tune; from a stream, back to the first one.
func (j *Jukebox) Skip(by string) {
	next := 0
	for i, t := range shared.JukeboxTunes {
		if t[0] == j.s.Track {
			next = (i + 1) % len(shared.JukeboxTunes)
		}
	}
	j.set(savedJukebox{On: true, Track: shared.JukeboxTunes[next][0], By: by})
}

// Stop turns it off; it says whether it was on.
func (j *Jukebox) Stop(by string) bool {
	if !j.s.On {
		return false
	}
	j.s.On, j.s.By = false, by
	j.save()
	return true
}

func (j *Jukebox) set(s savedJukebox) {
	s.StartedAt = ms(j.now())
	j.s = s
	j.save()
}

func (j *Jukebox) load() {
	b, err := os.ReadFile(j.file)
	if err != nil {
		return
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		return
	}
	track, _ := raw["track"].(string)
	var u string
	if track == shared.JukeboxStream {
		var why string
		if u, why = CheckStreamURL(raw["url"]); why != "" {
			return
		}
	} else if _, ok := tuneTitle(track); !ok {
		return
	}
	s := savedJukebox{On: raw["on"] == true, Track: track, URL: u, StartedAt: ms(j.now())}
	if by, ok := raw["by"].(string); ok {
		s.By = cut(by, 24)
	}
	if at, ok := raw["startedAt"].(float64); ok {
		s.StartedAt = at
	}
	j.s = s
}

func (j *Jukebox) save() {
	b, _ := json.MarshalIndent(j.s, "", "  ")
	_ = os.WriteFile(j.file, b, 0o600)
}

// cut is s's first n UTF-16 units, as JavaScript's slice.
func cut(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r > 0xffff {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// TrackTitle is what's on, for the hint bar and the jukebox's own display: a tune's title, or where
// the stream comes from (trackTitle in src/shared/jukebox.ts).
func TrackTitle(track, streamURL string) string {
	if track != shared.JukeboxStream {
		if t, ok := tuneTitle(track); ok {
			return t
		}
		return "A tune"
	}
	u, err := url.Parse(streamURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "A stream"
	}
	var file string
	parts := strings.Split(u.EscapedPath(), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" {
			file = parts[i]
			break
		}
	}
	if f, err := url.PathUnescape(file); err == nil {
		file = f
	} else {
		return "A stream"
	}
	if file != "" {
		return u.Hostname() + " · " + file
	}
	return u.Hostname()
}

// CheckStreamURL is a pasted link as the jukebox keeps it, or why it can't play it
// (checkStreamUrl in src/shared/jukebox.ts).
func CheckStreamURL(raw any) (string, string) {
	return webLink(raw, "Paste a link to a stream or an audio file", "Only http and https links can play on the jukebox")
}

// webLink is a pasted http(s) link the way a browser writes it out, or why it isn't one.
func webLink(raw any, empty, notHTTP string) (string, string) {
	s, _ := raw.(string)
	s = strings.TrimSpace(s)
	if s == "" {
		return "", empty
	}
	if utf16Len(s) > 2048 {
		return "", "That link is too long"
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return "", "That isn't a web link. Paste an address that starts with https://"
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", notHTTP
	}
	if u.Host == "" {
		return "", "That isn't a web link. Paste an address that starts with https://"
	}
	host := strings.ToLower(u.Hostname())
	if p := u.Port(); p != "" && !(scheme == "http" && p == "80") && !(scheme == "https" && p == "443") {
		host += ":" + p
	}
	out := scheme + "://"
	if u.User != nil {
		out += u.User.String() + "@"
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	out += host + path
	if u.RawQuery != "" || u.ForceQuery {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" || strings.HasSuffix(s, "#") {
		out += "#" + u.EscapedFragment()
	}
	return out, ""
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}
