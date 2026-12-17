package toys

// The pictures on the walls, fetched by the office (/api/image): browsers only let WebGL draw an
// image from another site when that site sends CORS headers, and most don't, so the office fetches
// them itself and serves them from its own origin, to signed-in people only (src/server/decor.ts).

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxImageBytes = 15 << 20
	cacheBytes    = 96 << 20
	cacheFor      = 30 * time.Minute
	fetchTimeout  = 12 * time.Second
)

// Image is a fetched picture, or (Status set) why there isn't one.
type Image struct {
	Type   string
	Body   []byte
	Status int
	Error  string
	at     time.Time
}

// Images fetches and keeps pictures for a while, the least recently used going first.
type Images struct {
	mu       sync.Mutex
	order    *list.List // of url, most recently used at the back
	cache    map[string]*list.Element
	entries  map[string]*Image
	bytes    int
	inflight map[string]chan struct{}
	client   *http.Client
}

func NewImages() *Images {
	return &Images{order: list.New(), cache: map[string]*list.Element{}, entries: map[string]*Image{}, inflight: map[string]chan struct{}{}, client: &http.Client{Timeout: fetchTimeout}}
}

// Get is the picture at raw, from the cache while it's fresh.
func (im *Images) Get(raw string) *Image {
	link, why := CheckImageURL(raw)
	if why != "" {
		return &Image{Status: 400, Error: why}
	}
	for {
		im.mu.Lock()
		if e, ok := im.entries[link]; ok && time.Since(e.at) < cacheFor {
			im.order.MoveToBack(im.cache[link])
			im.mu.Unlock()
			return e
		}
		if wait, ok := im.inflight[link]; ok {
			im.mu.Unlock()
			<-wait
			// The same link asked for while it was on its way: what it got, failure included.
			im.mu.Lock()
			if e, ok := im.entries[link]; ok {
				im.mu.Unlock()
				return e
			}
			im.mu.Unlock()
			continue
		}
		done := make(chan struct{})
		im.inflight[link] = done
		im.mu.Unlock()
		got := im.fetch(link)
		im.mu.Lock()
		delete(im.inflight, link)
		if got.Status == 0 {
			im.keep(link, got)
		}
		im.mu.Unlock()
		close(done)
		return got
	}
}

func (im *Images) keep(link string, e *Image) {
	if old, ok := im.entries[link]; ok {
		im.bytes -= len(old.Body)
		im.order.Remove(im.cache[link])
	}
	e.at = time.Now()
	im.entries[link] = e
	im.cache[link] = im.order.PushBack(link)
	im.bytes += len(e.Body)
	for im.bytes > cacheBytes && im.order.Len() > 0 {
		front := im.order.Front()
		k := front.Value.(string)
		im.order.Remove(front)
		im.bytes -= len(im.entries[k].Body)
		delete(im.entries, k)
		delete(im.cache, k)
	}
}

func (im *Images) fetch(link string) *Image {
	u, _ := url.Parse(link)
	host := u.Host
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", link, nil)
	req.Header.Set("accept", "image/avif,image/webp,image/png,image/svg+xml,image/*;q=0.8,*/*;q=0.5")
	req.Header.Set("user-agent", "Mozilla/5.0 (compatible; agent-office; +https://github.com/AgentSystemLabs/agent-office)")
	res, err := im.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return &Image{Status: 504, Error: host + " took too long to answer"}
		}
		var dns *net.DNSError
		if errors.As(err, &dns) {
			return &Image{Status: 502, Error: "Couldn't reach " + host + " (ENOTFOUND)"}
		}
		return &Image{Status: 502, Error: "Couldn't reach " + host}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		text := http.StatusText(res.StatusCode)
		if text != "" {
			text = " " + text
		}
		return &Image{Status: 502, Error: fmt.Sprintf("%s answered %d%s", host, res.StatusCode, text)}
	}
	typ, _, _ := mime.ParseMediaType(res.Header.Get("content-type"))
	typ = strings.ToLower(typ)
	if typ == "text/html" || typ == "application/xhtml+xml" {
		return &Image{Status: 415, Error: "That link is a web page, not an image. Right-click the picture and choose “Copy image address”."}
	}
	tooBig := &Image{Status: 413, Error: "That image is over 15 MB. Try a smaller one."}
	if n, err := strconv.ParseInt(res.Header.Get("content-length"), 10, 64); err == nil && n > maxImageBytes {
		return tooBig
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxImageBytes+1))
	if err != nil {
		return &Image{Status: 502, Error: host + " stopped sending the image halfway"}
	}
	if len(body) > maxImageBytes {
		return tooBig
	}
	if !strings.HasPrefix(typ, "image/") {
		sniffed := sniff(body)
		if sniffed == "" {
			if typ != "" {
				return &Image{Status: 415, Error: "That link isn't an image (it's " + typ + ")"}
			}
			return &Image{Status: 415, Error: "That link isn't an image"}
		}
		typ = sniffed
	}
	return &Image{Type: typ, Body: body}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// sniff recognizes common image formats from their first bytes, for hosts that don't say.
func sniff(b []byte) string {
	at := func(i int, s string) bool { return len(b) >= i+len(s) && string(b[i:i+len(s)]) == s }
	switch {
	case at(0, "\x89PNG"):
		return "image/png"
	case at(0, "\xff\xd8\xff"):
		return "image/jpeg"
	case at(0, "GIF8"):
		return "image/gif"
	case at(0, "RIFF") && at(8, "WEBP"):
		return "image/webp"
	case at(4, "ftypavif") || at(4, "ftypavis"):
		return "image/avif"
	case at(0, "BM"):
		return "image/bmp"
	case at(0, "\x00\x00\x01\x00"):
		return "image/x-icon"
	}
	head := b[:min(len(b), 512)]
	h := strings.ToLower(strings.TrimLeft(string(head), " \t\r\n\f\v"))
	if strings.HasPrefix(h, "<svg") || (strings.HasPrefix(h, "<?xml") && strings.Contains(h, "<svg")) {
		return "image/svg+xml"
	}
	return ""
}
