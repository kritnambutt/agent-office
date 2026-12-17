// Package webhook is the office's Slack / Discord webhook (src/server/webhook.ts). When an agent
// worker starts waiting on input or finishes its turn, and is still that way a few seconds later
// with nobody at its terminal, the channel gets a line about it. Set from ⚙️ Settings (or
// --webhook) and kept in webhook.json.
package webhook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

var (
	// Settle is how long a worker has to stay put before the channel hears about it, so a flicker never posts.
	Settle = 5 * time.Second
	// gap: Slack and Discord both throttle a webhook to about one message a second.
	gap = 1100 * time.Millisecond
)

const (
	timeout = 10 * time.Second
	// maxBacklog: more than this many posts waiting means a stuck channel; the extras are dropped.
	maxBacklog = 20
)

type saved struct {
	URL string  `json:"url"`
	By  string  `json:"by"`
	At  float64 `json:"at"`
}

type message struct {
	kind, title, detail, project string
	worker                       *protocol.WorkerInfo
}

type job struct {
	saved *saved
	msg   message
	reply chan string
}

type seen struct {
	info    protocol.WorkerInfo
	project string
}

// Webhook is the office's webhook. OnState hears its state when a post changes it, with nothing locked.
type Webhook struct {
	file    string
	onState func(protocol.NotifyState)
	client  *http.Client

	mu         sync.Mutex
	saved      *saved
	err        string
	lastSentAt float64
	latest     map[string]seen
	pending    map[string]*time.Timer
	backlog    int
	jobs       chan job
	done       chan struct{}
}

// Open opens the webhook webhook.json in dataDir keeps.
func Open(dataDir string, onState func(protocol.NotifyState)) *Webhook {
	w := &Webhook{file: filepath.Join(dataDir, "webhook.json"), onState: onState, client: &http.Client{Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirected") }},
		latest: map[string]seen{}, pending: map[string]*time.Timer{}, jobs: make(chan job, maxBacklog), done: make(chan struct{})}
	var s map[string]any
	if raw, err := os.ReadFile(w.file); err == nil && json.Unmarshal(raw, &s) == nil {
		if u, ok := s["url"].(string); ok && parse(u) != nil {
			w.saved = &saved{URL: u, By: "?", At: float64(time.Now().UnixMilli())}
			if by, ok := s["by"].(string); ok {
				w.saved.By = by
			}
			if at, ok := s["at"].(float64); ok {
				w.saved.At = at
			}
		}
	}
	go w.sender()
	return w
}

func parse(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" && u.Opaque == "" {
		return nil
	}
	return u
}

var discordHost = regexp.MustCompile(`^(ptb\.|canary\.)?discord(app)?\.com$`)

// Kind is which chat a webhook posts to.
func Kind(u *url.URL) protocol.WebhookKind {
	switch {
	case u.Hostname() == "hooks.slack.com":
		return "slack"
	case discordHost.MatchString(u.Hostname()) && strings.HasPrefix(u.Path, "/api/webhooks/"):
		return "discord"
	}
	return "other"
}

// hint is where the webhook goes, without the secret part of its path: "hooks.slack.com/…/x7Qe".
func hint(u *url.URL) string {
	p := strings.TrimRight(u.EscapedPath(), "/")
	return u.Host + "/…" + p[max(0, len(p)-4):]
}

// State is the webhook as ⚙️ Settings shows it: never the URL itself, which lets anyone post to the channel.
func (w *Webhook) State() protocol.NotifyState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state()
}

func (w *Webhook) state() protocol.NotifyState {
	if w.saved == nil {
		return protocol.NotifyState{}
	}
	u := parse(w.saved.URL)
	s := protocol.NotifyState{Webhook: &protocol.NotifyStateWebhook{Kind: Kind(u), Hint: hint(u), By: w.saved.By, At: w.saved.At}}
	if w.err != "" {
		e := w.err
		s.Error = &e
	}
	if w.lastSentAt != 0 {
		t := w.lastSentAt
		s.LastSentAt = &t
	}
	return s
}

// Set points the office at a new webhook ("" removes it). It says why it can't, if it can't.
func (w *Webhook) Set(raw, by string) string {
	text := strings.TrimSpace(raw)
	w.mu.Lock()
	defer w.mu.Unlock()
	if text == "" {
		w.saved = nil
	} else {
		u := parse(text)
		if u == nil {
			return "That isn't a link. Paste the webhook URL from Slack or Discord."
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			return "The webhook has to be an http(s) link"
		}
		if len(utf16.Encode([]rune(text))) > 2000 {
			return "That link is too long"
		}
		w.saved = &saved{URL: u.String(), By: by, At: float64(time.Now().UnixMilli())}
	}
	w.err, w.lastSentAt = "", 0
	var save any = struct{}{}
	if w.saved != nil {
		save = w.saved
	}
	if b, err := json.MarshalIndent(save, "", "  "); err == nil {
		// Disk issues shouldn't take the office down.
		_ = os.WriteFile(w.file, b, 0o600)
	}
	return ""
}

// OnWorker hears every worker update; project is the floor it's on.
func (w *Webhook) OnWorker(info protocol.WorkerInfo, project string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	prev, had := w.latest[info.Id]
	w.latest[info.Id] = seen{info, project}
	if info.Kind != "agent" || !had || prev.info.Status == info.Status {
		return
	}
	w.cancel(info.Id)
	if info.Status != "needs_input" && info.Status != "done" {
		return
	}
	status := info.Status
	w.pending[info.Id] = time.AfterFunc(Settle, func() {
		w.mu.Lock()
		delete(w.pending, info.Id)
		cur, ok := w.latest[info.Id]
		w.mu.Unlock()
		// Someone opened its terminal (or it moved on) meanwhile: they've got it.
		if !ok || cur.info.Status != status || cur.info.Acked || len(cur.info.Viewers) > 0 {
			return
		}
		w.alert(cur.info, cur.project)
	})
}

// OnWorkerGone hears a worker went home.
func (w *Webhook) OnWorkerGone(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cancel(id)
	delete(w.latest, id)
}

func (w *Webhook) cancel(id string) {
	if t := w.pending[id]; t != nil {
		t.Stop()
		delete(w.pending, id)
	}
}

// Test posts a test message, and says why it didn't get through, if it didn't. Blocking.
func (w *Webhook) Test(by, project string) string {
	return w.post(message{kind: "test", title: "🔔 " + by + " connected " + project + " to this channel", detail: "Workers that need input or finish will show up here.", project: project})
}

// Stop stops posting.
func (w *Webhook) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.pending {
		w.cancel(id)
	}
	select {
	case <-w.done:
	default:
		close(w.done)
	}
}

var spaces = regexp.MustCompile(`\s+`)

func oneLine(s string, n int) string {
	t := utf16.Encode([]rune(strings.TrimSpace(spaces.ReplaceAllString(s, " "))))
	if len(t) > n {
		return string(utf16.Decode(t[:n-1])) + "…"
	}
	return string(utf16.Decode(t))
}

func (w *Webhook) alert(info protocol.WorkerInfo, project string) {
	what := "✅ " + info.Name + " is done"
	var detail *string
	if info.Status == "needs_input" {
		what = "🙋 " + info.Name + " needs input"
		detail = info.Activity
		if detail == nil && info.Task != nil {
			detail = &info.Task.Summary
		}
	} else {
		if info.Task != nil {
			detail = &info.Task.Summary
		}
		if detail == nil {
			detail = info.Prompt
		}
	}
	task := ""
	if info.Task != nil && info.Task.Name != "" {
		task = " — " + oneLine(info.Task.Name, 80)
	}
	m := message{kind: string(info.Status), title: what + " in " + project + task, project: project, worker: &info}
	if detail != nil && *detail != "" {
		m.detail = oneLine(*detail, 300)
	}
	go w.post(m)
}

func (w *Webhook) post(m message) string {
	w.mu.Lock()
	if w.saved == nil {
		w.mu.Unlock()
		return "No webhook is set"
	}
	if w.backlog >= maxBacklog {
		w.mu.Unlock()
		return "Too many messages are waiting to be posted"
	}
	w.backlog++
	j := job{w.saved, m, make(chan string, 1)}
	w.mu.Unlock()
	select {
	case w.jobs <- j:
	case <-w.done:
		return "The office is closing"
	}
	return <-j.reply
}

// sender posts one message at a time, a little apart.
func (w *Webhook) sender() {
	for {
		select {
		case <-w.done:
			return
		case j := <-w.jobs:
			j.reply <- w.send(j.saved, j.msg)
			w.mu.Lock()
			w.backlog--
			w.mu.Unlock()
			time.Sleep(gap)
		}
	}
}

var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func (w *Webhook) send(s *saved, m message) string {
	u := parse(s.URL)
	var body any
	switch Kind(u) {
	case "slack":
		text := "*" + slackEscape.Replace(m.title) + "*"
		if m.detail != "" {
			text += "\n>" + slackEscape.Replace(m.detail)
		}
		body = map[string]any{"text": text}
	case "discord":
		content := "**" + m.title + "**"
		if m.detail != "" {
			content += "\n> " + m.detail
		}
		// No @everyone or role pings, whatever a worker's text says.
		body = map[string]any{"content": content, "username": "Agent Office", "allowed_mentions": map[string]any{"parse": []string{}}}
	default:
		text := m.title
		if m.detail != "" {
			text += "\n" + m.detail
		}
		b := map[string]any{"text": text, "event": m.kind, "project": m.project}
		if wk := m.worker; wk != nil {
			info := map[string]any{"id": wk.Id, "name": wk.Name, "desk": wk.DeskId, "status": wk.Status}
			if wk.Task != nil {
				info["task"] = wk.Task.Name
			}
			if wk.Worktree != nil {
				info["branch"] = wk.Worktree.Branch
			}
			b["worker"] = info
		}
		body = b
	}
	payload, _ := json.Marshal(body)
	why := ""
	res, err := w.client.Post(u.String(), "application/json", bytes.NewReader(payload))
	switch {
	case err != nil && errors.Is(err, os.ErrDeadlineExceeded) || err != nil && strings.Contains(err.Error(), "Client.Timeout"):
		why = "The webhook did not answer in time"
	case err != nil:
		why = "Couldn't reach the webhook: " + err.Error()
	default:
		text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		res.Body.Close()
		if res.StatusCode/100 != 2 {
			said := oneLine(string(text), 120)
			if said == "" {
				said = oneLine(http.StatusText(res.StatusCode), 120)
			}
			why = fmt.Sprintf("The webhook answered %d", res.StatusCode)
			if said != "" {
				why += ": " + said
			}
		}
	}
	w.mu.Lock()
	// The link was changed while this was on its way; its outcome says nothing about the new one.
	if w.saved != s {
		w.mu.Unlock()
		return why
	}
	if why != "" {
		log.Printf("agent-office: webhook: %s", why)
	}
	changed := why != w.err || why == ""
	if changed {
		w.err = why
		if why == "" {
			w.lastSentAt = float64(time.Now().UnixMilli())
		}
	}
	state := w.state()
	w.mu.Unlock()
	if changed && w.onState != nil {
		w.onState(state)
	}
	return why
}
