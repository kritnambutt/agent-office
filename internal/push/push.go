// Package push sends web push notifications to the phones and browsers that asked for them on
// /lite. Like the webhook, it hears every worker update, and when an agent worker starts waiting on
// input or finishes its turn and is still that way a few seconds later with nobody at its terminal,
// every subscribed browser gets a notification, even with the page closed. The office signs each
// push with its own VAPID key (RFC 8292) and encrypts it for the browser (RFC 8291); the key and
// the subscriptions are kept in push.json.
package push

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

var (
	// Settle is how long a worker has to stay put before anyone's phone buzzes, so a flicker never does.
	Settle = 5 * time.Second
	// allowed says whether a subscription's endpoint is a push service's, so the office never posts
	// anywhere else on a browser's say-so. Tests point it at their own server.
	allowed = func(u *url.URL) bool {
		if u.Scheme != "https" || u.Port() != "" {
			return false
		}
		host := strings.ToLower(u.Hostname())
		for _, s := range []string{".googleapis.com", ".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"} {
			if strings.HasSuffix(host, s) {
				return true
			}
		}
		return false
	}
)

const (
	// maxSubs: one per browser that turned notifications on; more than this and the oldest goes.
	maxSubs = 50
	timeout = 15 * time.Second
	// contact is the VAPID subject, how a push service reaches whoever runs the sender.
	contact = "https://github.com/AgentSystemLabs/agent-office"
)

// Sub is one browser's push subscription, as PushSubscription.toJSON() gives it.
type Sub struct {
	Endpoint string  `json:"endpoint"`
	P256dh   string  `json:"p256dh"`
	Auth     string  `json:"auth"`
	By       string  `json:"by"`
	At       float64 `json:"at"`
}

type stored struct {
	Key  string `json:"key"` // the VAPID private key, base64url
	Subs []Sub  `json:"subs"`
}

// Message is what a notification says, as the service worker (sw.js) reads it.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Tag   string `json:"tag,omitempty"`
	URL   string `json:"url"`
	// Sticky keeps it up until it's dealt with: a worker that needs input is blocked.
	Sticky bool `json:"sticky,omitempty"`
}

type seen struct {
	info    protocol.WorkerInfo
	project string
}

// Push is the office's web push.
type Push struct {
	file   string
	key    *ecdsa.PrivateKey
	public string
	client *http.Client

	mu      sync.Mutex
	subs    []Sub
	latest  map[string]seen
	pending map[string]*time.Timer
	stopped bool
}

var b64 = base64.RawURLEncoding

// Open opens the push that push.json in dataDir keeps, making the office a key the first time.
func Open(dataDir string) *Push {
	p := &Push{file: filepath.Join(dataDir, "push.json"), latest: map[string]seen{}, pending: map[string]*time.Timer{},
		client: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirected") }}}
	var s stored
	if raw, err := os.ReadFile(p.file); err == nil && json.Unmarshal(raw, &s) == nil {
		if b, err := b64.DecodeString(s.Key); err == nil {
			p.key, _ = ecdsa.ParseRawPrivateKey(elliptic.P256(), b)
		}
		p.subs = s.Subs
	}
	if p.key == nil {
		p.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		p.subs = nil
		p.save()
	}
	pub, _ := p.key.PublicKey.Bytes()
	p.public = b64.EncodeToString(pub)
	return p
}

// Key is the office's public key, the applicationServerKey a browser subscribes with.
func (p *Push) Key() string { return p.public }

func (p *Push) save() {
	raw, _ := p.key.Bytes()
	b, err := json.MarshalIndent(stored{Key: b64.EncodeToString(raw), Subs: p.subs}, "", "  ")
	if err == nil {
		// Disk issues shouldn't take the office down.
		_ = os.WriteFile(p.file, b, 0o600)
	}
}

// Subscribe keeps a browser's subscription and sends it a first notification, so whoever turned
// them on sees one arrive. It says why it can't, if it can't.
func (p *Push) Subscribe(endpoint, p256dh, auth, by string) string {
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 1000 || !allowed(u) {
		return "That isn't a push service this office sends to"
	}
	if k, err := b64.DecodeString(strings.TrimRight(p256dh, "=")); err != nil || len(k) != 65 {
		return "The subscription's key is wrong"
	}
	if a, err := b64.DecodeString(strings.TrimRight(auth, "=")); err != nil || len(a) != 16 {
		return "The subscription's secret is wrong"
	}
	sub := Sub{Endpoint: endpoint, P256dh: strings.TrimRight(p256dh, "="), Auth: strings.TrimRight(auth, "="), By: by, At: float64(time.Now().UnixMilli())}
	p.mu.Lock()
	p.subs = slices.DeleteFunc(p.subs, func(s Sub) bool { return s.Endpoint == endpoint })
	p.subs = append(p.subs, sub)
	if len(p.subs) > maxSubs {
		p.subs = p.subs[len(p.subs)-maxSubs:]
	}
	p.save()
	p.mu.Unlock()
	go p.deliver(sub, Message{Title: "🔔 Notifications are on", Body: "Workers that need you or finish will show up here.", Tag: "agent-office-on", URL: "/lite"}, false)
	return ""
}

// Unsubscribe forgets a browser's subscription.
func (p *Push) Unsubscribe(endpoint string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(p.subs)
	p.subs = slices.DeleteFunc(p.subs, func(s Sub) bool { return s.Endpoint == endpoint })
	if len(p.subs) != n {
		p.save()
	}
}

// Count is how many browsers get notifications.
func (p *Push) Count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.subs)
}

// OnWorker hears every worker update; project is the floor it's on.
func (p *Push) OnWorker(info protocol.WorkerInfo, project string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	prev, had := p.latest[info.Id]
	p.latest[info.Id] = seen{info, project}
	if info.Kind != "agent" || !had || prev.info.Status == info.Status {
		return
	}
	p.cancel(info.Id)
	if info.Status != "needs_input" && info.Status != "done" || len(p.subs) == 0 || p.stopped {
		return
	}
	status := info.Status
	p.pending[info.Id] = time.AfterFunc(Settle, func() {
		p.mu.Lock()
		delete(p.pending, info.Id)
		cur, ok := p.latest[info.Id]
		subs := slices.Clone(p.subs)
		stopped := p.stopped
		p.mu.Unlock()
		// Someone opened its terminal (or it moved on) meanwhile: they've got it.
		if stopped || !ok || cur.info.Status != status || cur.info.Acked || len(cur.info.Viewers) > 0 {
			return
		}
		m := alert(cur.info, cur.project)
		for _, s := range subs {
			go p.deliver(s, m, status == "needs_input")
		}
	})
}

// OnWorkerGone hears a worker went home.
func (p *Push) OnWorkerGone(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancel(id)
	delete(p.latest, id)
}

func (p *Push) cancel(id string) {
	if t := p.pending[id]; t != nil {
		t.Stop()
		delete(p.pending, id)
	}
}

// Stop stops sending.
func (p *Push) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopped = true
	for id := range p.pending {
		p.cancel(id)
	}
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// alert is what a worker waiting on someone says: who, where, and what about.
func alert(info protocol.WorkerInfo, project string) Message {
	m := Message{Title: "✅ " + info.Name + " is done", Tag: "worker-" + info.Id, URL: "/lite?worker=" + url.QueryEscape(info.Id)}
	var lines []string
	if info.Task != nil && info.Task.Name != "" {
		lines = append(lines, clip(info.Task.Name, 80))
	}
	var detail *string
	if info.Status == "needs_input" {
		m.Title, m.Sticky = "🙋 "+info.Name+" needs you", true
		detail = info.Activity
	}
	if detail == nil && info.Task != nil && info.Task.Summary != "" {
		detail = &info.Task.Summary
	}
	if detail == nil {
		detail = info.Prompt
	}
	if detail != nil && *detail != "" {
		lines = append(lines, clip(*detail, 200))
	}
	if project != "" {
		m.Title += " · " + clip(project, 40)
	}
	m.Body = strings.Join(lines, "\n")
	return m
}

// deliver sends one notification to one browser; a subscription its push service says is gone is forgotten.
func (p *Push) deliver(s Sub, m Message, urgent bool) {
	ua, _ := b64.DecodeString(s.P256dh)
	secret, _ := b64.DecodeString(s.Auth)
	payload, _ := json.Marshal(m)
	body, err := encrypt(payload, ua, secret)
	if err != nil {
		log.Printf("agent-office: push: %v", err)
		return
	}
	auth, err := p.vapid(s.Endpoint, time.Now())
	if err != nil {
		return
	}
	req, err := http.NewRequest("POST", s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", "86400")
	req.Header.Set("Authorization", auth)
	if urgent {
		req.Header.Set("Urgency", "high")
	}
	res, err := p.client.Do(req)
	if err != nil {
		log.Printf("agent-office: push to %s: %v", hostOf(s.Endpoint), err)
		return
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		p.Unsubscribe(s.Endpoint)
	case res.StatusCode >= 300:
		log.Printf("agent-office: push to %s: %s", hostOf(s.Endpoint), res.Status)
	}
}

func hostOf(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		return u.Host
	}
	return "?"
}
