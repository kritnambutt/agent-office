// Package board is the message board a /team or /swarm project's workers share: they post short
// summaries, read what's new, and wait for someone to @mention them while the office holds the
// call, so waiting costs no tokens. A board is laid out as Antigravity lays out its swarms
// (internal/agyswarm), under <office data>/swarms/brain/<id>/.system_generated/swarm/, so the
// replay page's swarms tab shows it with theirs:
//
//   - board.jsonl: a post a line, {seq, agent, kind, text, time};
//   - members.json: {title, members: {<name>: {role, phase, model, wake_mode, last_read_seq}}};
//   - plan.json: {goal: {title}, tasks: {<name>: <focus>}};
//   - swarm.json: {version, backend: "office", swarm_id, created_at}.
package board

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
)

// App is the name the swarms tab gives the office's own boards.
const App = "office"

// MaxPost is the most a post may say, in bytes.
const MaxPost = 4000

// Root is where an office keeps its boards, for agyswarm.Reader.Roots[App].
func Root(dataDir string) string { return filepath.Join(dataDir, "swarms") }

var mention = regexp.MustCompile(`@([A-Za-z0-9][\w-]*)`)

// Board is one project's board.
type Board struct {
	ID  string
	dir string

	mu      sync.Mutex
	seq     int64
	members members
	plan    plan
	// changed is closed, and replaced, on each post.
	changed chan struct{}
	// waiting counts each agent's calls held in Wait, for its lane.
	waiting map[string]int
}

type member struct {
	Role        string `json:"role,omitempty"`
	Phase       string `json:"phase"`
	Model       string `json:"model,omitempty"`
	WakeMode    string `json:"wake_mode"`
	LastReadSeq int64  `json:"last_read_seq"`
}

type members struct {
	Title   string             `json:"title"`
	Members map[string]*member `json:"members"`
}

type plan struct {
	Goal struct {
		Title string `json:"title"`
	} `json:"goal"`
	Tasks map[string]string `json:"tasks"`
}

// Create makes a new board under root, for a project titled title with goal.
func Create(root, title, goal string) (*Board, error) {
	id := uuid()
	b := &Board{ID: id, dir: filepath.Join(root, "brain", id, ".system_generated", "swarm"), changed: make(chan struct{})}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return nil, err
	}
	b.members = members{Title: title, Members: map[string]*member{}}
	b.plan.Goal.Title = goal
	b.plan.Tasks = map[string]string{}
	meta := map[string]any{"version": 1, "backend": App, "swarm_id": id, "created_at": time.Now().UTC().Format(time.RFC3339)}
	return b, errors.Join(writeJSON(filepath.Join(b.dir, "swarm.json"), meta), b.saveLocked(), os.WriteFile(filepath.Join(b.dir, "board.jsonl"), nil, 0o600))
}

// Open opens the board id under root, as an office that restarted finds it.
func Open(root, id string) (*Board, error) {
	b := &Board{ID: id, dir: filepath.Join(root, "brain", id, ".system_generated", "swarm"), changed: make(chan struct{})}
	if strings.ContainsAny(id, `/\.`) || id == "" {
		return nil, os.ErrNotExist
	}
	if err := readJSON(filepath.Join(b.dir, "members.json"), &b.members); err != nil {
		return nil, err
	}
	if b.members.Members == nil {
		b.members.Members = map[string]*member{}
	}
	_ = readJSON(filepath.Join(b.dir, "plan.json"), &b.plan)
	if b.plan.Tasks == nil {
		b.plan.Tasks = map[string]string{}
	}
	_ = agyswarm.Scan(b.file(), func(p agyswarm.Post) bool {
		b.seq = max(b.seq, p.Seq)
		return true
	})
	return b, nil
}

func (b *Board) file() string { return filepath.Join(b.dir, "board.jsonl") }

// Join adds a worker to the board, with its role, model and focus.
func (b *Board) Join(name, role, model, focus string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.members.Members[name] = &member{Role: role, Phase: "RUNNING", Model: model, WakeMode: "mentions", LastReadSeq: b.seq}
	b.plan.Tasks[name] = focus
	_ = b.saveLocked()
}

// Leave marks a worker's part done.
func (b *Board) Leave(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m := b.members.Members[name]; m != nil {
		m.Phase = "DONE"
		_ = b.saveLocked()
	}
}

// Member says whether name is on the board.
func (b *Board) Member(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.members.Members[name] != nil
}

// Post puts text on the board as agent, with kind ("" for a plain post, "brief", "handoff"), and
// returns its seq.
func (b *Board) Post(agent, kind, text string) (int64, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > MaxPost || strings.ContainsRune(text, 0) {
		return 0, fmt.Errorf("Post 1 to %d bytes.", MaxPost)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	line := map[string]any{"seq": b.seq + 1, "agent": agent, "text": text, "time": time.Now().Format("2006-01-02 15:04:05")}
	if kind != "" {
		line["kind"] = kind
	}
	data, _ := json.Marshal(line)
	f, err := os.OpenFile(b.file(), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return 0, err
	}
	_, err = f.Write(append(data, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	b.seq++
	// Whoever posts has read the board up to their own post.
	if m := b.members.Members[agent]; m != nil {
		m.LastReadSeq = b.seq
		_ = b.saveLocked()
	}
	close(b.changed)
	b.changed = make(chan struct{})
	return b.seq, nil
}

// Read is the posts after seq after; after < 0 is after what agent last read. It marks them read.
func (b *Board) Read(agent string, after int64) []agyswarm.Post {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.readLocked(agent, after)
}

func (b *Board) readLocked(agent string, after int64) []agyswarm.Post {
	m := b.members.Members[agent]
	if after < 0 {
		after = 0
		if m != nil {
			after = m.LastReadSeq
		}
	}
	posts := []agyswarm.Post{}
	_ = agyswarm.Scan(b.file(), func(p agyswarm.Post) bool {
		if p.Seq > after {
			posts = append(posts, p)
		}
		return true
	})
	if m != nil && b.seq > m.LastReadSeq {
		m.LastReadSeq = b.seq
		_ = b.saveLocked()
	}
	return posts
}

// Control is the kind of a post that steers the whole team (stop, change course): only the office
// and a run's planner or lead post one, and it wakes everyone.
const Control = "control"

// Mentions says whether a post calls on agent: by name (any case), @all, or a control post.
func Mentions(p agyswarm.Post, agent string) bool {
	if p.Agent == agent {
		return false
	}
	if p.Kind == Control {
		return true
	}
	for _, m := range mention.FindAllStringSubmatch(p.Text, -1) {
		if strings.EqualFold(m[1], agent) || strings.EqualFold(m[1], "all") {
			return true
		}
	}
	// A name of more than one word ("@Worker 2"), up to a character a name doesn't go on with.
	text, at := strings.ToLower(p.Text), "@"+strings.ToLower(agent)
	for i := strings.Index(text, at); i >= 0; i = nextIndex(text, at, i) {
		end := i + len(at)
		if end == len(text) || !nameChar(rune(text[end])) {
			return true
		}
	}
	return false
}

func nextIndex(s, sub string, i int) int {
	j := strings.Index(s[i+1:], sub)
	if j < 0 {
		return -1
	}
	return i + 1 + j
}

func nameChar(r rune) bool {
	return r == '_' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 0x80
}

// Wait holds until a post after after (after < 0: after what agent last read) mentions agent, or
// ctx ends. It returns the posts since then, which it marks read, and whether one called on agent.
func (b *Board) Wait(ctx context.Context, agent string, after int64) ([]agyswarm.Post, bool) {
	b.mu.Lock()
	if b.waiting == nil {
		b.waiting = map[string]int{}
	}
	b.waiting[agent]++
	defer func() {
		b.mu.Lock()
		b.waiting[agent]--
		b.mu.Unlock()
	}()
	if after < 0 {
		after = 0
		if m := b.members.Members[agent]; m != nil {
			after = m.LastReadSeq
		}
	}
	for {
		var called bool
		_ = agyswarm.Scan(b.file(), func(p agyswarm.Post) bool {
			if p.Seq > after && Mentions(p, agent) {
				called = true
				return false
			}
			return true
		})
		if called {
			defer b.mu.Unlock()
			return b.readLocked(agent, after), true
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-changed:
			b.mu.Lock()
		case <-ctx.Done():
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.readLocked(agent, after), false
		}
	}
}

// saveLocked writes members.json and plan.json; b.mu is held.
func (b *Board) saveLocked() error {
	return errors.Join(writeJSON(filepath.Join(b.dir, "members.json"), b.members), writeJSON(filepath.Join(b.dir, "plan.json"), b.plan))
}

func writeJSON(file string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	temp := file + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, file)
}

func readJSON(file string, v any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// uuid is a random version 4 UUID, the shape the swarms tab takes for an id.
func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Roster is who is on a board: its goal, and each member's role, phase and focus.
type Roster struct {
	Title   string         `json:"title"`
	Goal    string         `json:"goal"`
	Members []RosterMember `json:"members"`
}

// RosterMember is one member of a Roster.
type RosterMember struct {
	Name  string `json:"name"`
	Role  string `json:"role,omitempty"`
	Phase string `json:"phase"`
	Model string `json:"model,omitempty"`
	Focus string `json:"focus,omitempty"`
	Read  int64  `json:"lastReadSeq"`
}

// Roster is the board's members, by name.
func (b *Board) Roster() Roster {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := Roster{Title: b.members.Title, Goal: b.plan.Goal.Title, Members: []RosterMember{}}
	for name, m := range b.members.Members {
		r.Members = append(r.Members, RosterMember{Name: name, Role: m.Role, Phase: m.Phase, Model: m.Model, Focus: b.plan.Tasks[name], Read: m.LastReadSeq})
	}
	slices.SortFunc(r.Members, func(a, b RosterMember) int { return strings.Compare(a.Name, b.Name) })
	return r
}

// Seq is the number of the board's latest post.
func (b *Board) Seq() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// Text is the roster as an agent reads it.
func (r Roster) Text() string {
	var w strings.Builder
	fmt.Fprintf(&w, "%s\nGoal: %s\n", r.Title, r.Goal)
	for _, m := range r.Members {
		fmt.Fprintf(&w, "- %s", m.Name)
		if m.Role != "" {
			fmt.Fprintf(&w, " (%s)", m.Role)
		}
		fmt.Fprintf(&w, " %s", m.Phase)
		if m.Focus != "" {
			fmt.Fprintf(&w, ": %s", m.Focus)
		}
		w.WriteString("\n")
	}
	return w.String()
}
