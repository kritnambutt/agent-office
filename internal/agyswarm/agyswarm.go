// Package agyswarm reads the swarms Antigravity runs, as Antigravity leaves them on disk, so the
// office can show them without taking part: read-only, never written to. A swarm lives in its
// coordinator's conversation folder, <app>/brain/<conversation>/.system_generated/swarm/ (the
// office's own project boards, internal/board, are laid out the same way under "office"):
//
//   - board.jsonl: the message board, one post a line: {seq, agent, kind?, request_id, text,
//     time} with time as "2006-01-02 15:04:05" on the machine's clock, and kind "brief" on the
//     coordinator's briefs;
//   - members.json: {title, members: {<name>: {conversation_id, role, phase, model, wake_mode,
//     last_read_seq, killed, …}}};
//   - plan.json: {goal: {title, line}, tasks: {<name>: <task>}, threads: [{id, title, goal, tasks}]};
//   - swarm.json: {version, backend, swarm_id, created_at}.
//
// The format was read off swarms on a real machine (Antigravity 2.41); nothing of theirs is kept
// here. Fields this package doesn't know are passed over, and a file it can't read is left out.
package agyswarm

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/events"
)

// MaxText is the most of a post's text a read gives, in bytes.
const MaxText = 16 * 1024

// maxLine is the longest board line read as a post.
const maxLine = 1 << 20

// convID is what a conversation's folder is named.
var convID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

var mention = regexp.MustCompile(`@([A-Za-z0-9][\w-]*)`)
var ref = regexp.MustCompile(`(?:^|[\s(])#(\d{1,6})\b`)

// Apps are the folders Antigravity keeps its conversations in, under ~/.gemini: the desktop
// app's, the CLI's (agy) and the IDE's.
var Apps = []string{"antigravity", "antigravity-cli", "antigravity-ide"}

// Reader finds and reads the swarms under its roots.
type Reader struct {
	// Roots are the app folders, by name (antigravity → ~/.gemini/antigravity).
	Roots map[string]string
}

// New reads the swarms of every Antigravity app under home's .gemini.
func New(home string) *Reader {
	r := &Reader{Roots: map[string]string{}}
	for _, app := range Apps {
		r.Roots[app] = filepath.Join(home, ".gemini", app)
	}
	return r
}

// Member is one of a swarm's agents.
type Member struct {
	Name           string `json:"name"`
	ConversationID string `json:"conversationId,omitempty"`
	Role           string `json:"role,omitempty"`
	// Phase is where it is (RUNNING, KILLED…), as Antigravity says.
	Phase string `json:"phase,omitempty"`
	Model string `json:"model,omitempty"`
	// WakeMode is what wakes it on the board: mentions, anything, working.
	WakeMode    string `json:"wakeMode,omitempty"`
	LastReadSeq int64  `json:"lastReadSeq"`
	Killed      bool   `json:"killed,omitempty"`
	// Task is what the plan gives it to do.
	Task string `json:"task,omitempty"`
	// Posts is how many posts on the board are its.
	Posts int `json:"posts"`
}

// Thread is one of the plan's lines of work.
type Thread struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Goal  string   `json:"goal,omitempty"`
	Tasks []string `json:"tasks,omitempty"`
}

// Swarm is a swarm as the list shows it, and with Members and Threads when it's read whole.
type Swarm struct {
	// ID is its coordinator's conversation.
	ID        string   `json:"id"`
	App       string   `json:"app"`
	Title     string   `json:"title"`
	Goal      string   `json:"goal,omitempty"`
	GoalLine  string   `json:"goalLine,omitempty"`
	Backend   string   `json:"backend,omitempty"`
	CreatedAt int64    `json:"createdAt,omitempty"`
	LastAt    int64    `json:"lastAt"`
	Posts     int64    `json:"posts"`
	Agents    int      `json:"agents"`
	Running   int      `json:"running"`
	Members   []Member `json:"members,omitempty"`
	Threads   []Thread `json:"threads,omitempty"`
}

// Post is one post on a board.
type Post struct {
	Seq   int64  `json:"seq"`
	Agent string `json:"agent"`
	Kind  string `json:"kind,omitempty"`
	At    int64  `json:"at"`
	Text  string `json:"text"`
	// TextCut is how long the text was, when it was cut at MaxText.
	TextCut int `json:"textCut,omitempty"`
	// Mentions are the agents it names (@name), Refs the posts it points to (#n).
	Mentions []string `json:"mentions,omitempty"`
	Refs     []int64  `json:"refs,omitempty"`
}

// Board is a page of a swarm's board.
type Board struct {
	Swarm Swarm  `json:"swarm"`
	Posts []Post `json:"posts"`
	More  bool   `json:"more"`
}

func (r *Reader) dir(app, id string) string {
	return filepath.Join(r.Roots[app], "brain", id, ".system_generated", "swarm")
}

// List is every swarm found, the one posted to last first.
func (r *Reader) List() []Swarm {
	out := []Swarm{}
	apps := make([]string, 0, len(r.Roots))
	for app := range r.Roots {
		apps = append(apps, app)
	}
	slices.Sort(apps)
	for _, app := range apps {
		convs, err := os.ReadDir(filepath.Join(r.Roots[app], "brain"))
		if err != nil {
			continue
		}
		for _, c := range convs {
			if !c.IsDir() || !convID.MatchString(c.Name()) {
				continue
			}
			if s, err := r.summary(app, c.Name()); err == nil {
				out = append(out, s)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Swarm) int { return cmp.Compare(b.LastAt, a.LastAt) })
	return out
}

// find is the app a swarm is in.
func (r *Reader) find(id string) (string, bool) {
	if !convID.MatchString(id) {
		return "", false
	}
	for app := range r.Roots {
		if info, err := os.Stat(filepath.Join(r.dir(app, id), "board.jsonl")); err == nil && info.Mode().IsRegular() {
			return app, true
		}
	}
	return "", false
}

// summary is a swarm without its members' details.
func (r *Reader) summary(app, id string) (Swarm, error) {
	dir := r.dir(app, id)
	info, err := os.Stat(filepath.Join(dir, "board.jsonl"))
	if err != nil || !info.Mode().IsRegular() {
		return Swarm{}, errors.Join(err, os.ErrNotExist)
	}
	s := Swarm{ID: id, App: app, LastAt: info.ModTime().UnixMilli()}
	var meta struct {
		Backend   string `json:"backend"`
		CreatedAt string `json:"created_at"`
	}
	if readJSON(filepath.Join(dir, "swarm.json"), &meta) == nil {
		s.Backend = meta.Backend
		if t, err := time.Parse(time.RFC3339, meta.CreatedAt); err == nil {
			s.CreatedAt = t.UnixMilli()
		}
	}
	plan := readPlan(dir)
	s.Goal, s.GoalLine = plan.Goal.Title, plan.Goal.Line
	members, title := readMembers(dir, plan)
	s.Title = cmp.Or(title, s.Goal, "Swarm "+id[:8])
	s.Agents = len(members)
	for _, m := range members {
		if !m.Killed && m.Phase != "KILLED" && m.Phase != "DONE" {
			s.Running++
		}
	}
	s.Posts = lastSeq(filepath.Join(dir, "board.jsonl"))
	return s, nil
}

type plan struct {
	Goal struct {
		Title string `json:"title"`
		Line  string `json:"line"`
	} `json:"goal"`
	Tasks   map[string]string `json:"tasks"`
	Threads []Thread          `json:"threads"`
}

func readPlan(dir string) plan {
	var p plan
	_ = readJSON(filepath.Join(dir, "plan.json"), &p)
	return p
}

func readMembers(dir string, p plan) ([]Member, string) {
	var raw struct {
		Title   string `json:"title"`
		Members map[string]struct {
			ConversationID string `json:"conversation_id"`
			Role           string `json:"role"`
			Phase          string `json:"phase"`
			Model          string `json:"model"`
			AppliedModel   string `json:"applied_model"`
			WakeMode       string `json:"wake_mode"`
			LastReadSeq    int64  `json:"last_read_seq"`
			Killed         bool   `json:"killed"`
		} `json:"members"`
	}
	if readJSON(filepath.Join(dir, "members.json"), &raw) != nil {
		return nil, ""
	}
	out := make([]Member, 0, len(raw.Members))
	for name, m := range raw.Members {
		out = append(out, Member{
			Name: name, ConversationID: m.ConversationID, Role: m.Role, Phase: m.Phase, Model: cmp.Or(m.Model, m.AppliedModel),
			WakeMode: m.WakeMode, LastReadSeq: m.LastReadSeq, Killed: m.Killed, Task: p.Tasks[name],
		})
	}
	// The coordinator first, then by name.
	slices.SortFunc(out, func(a, b Member) int {
		if (a.Role == "coordinator") != (b.Role == "coordinator") {
			if a.Role == "coordinator" {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out, raw.Title
}

func readJSON(file string, v any) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Read is a swarm whole, and up to limit posts of its board after seq after (0: from the start).
func (r *Reader) Read(id string, after int64, limit int) (Board, error) {
	app, ok := r.find(id)
	if !ok {
		return Board{}, os.ErrNotExist
	}
	s, err := r.summary(app, id)
	if err != nil {
		return Board{}, err
	}
	dir := r.dir(app, id)
	plan := readPlan(dir)
	s.Members, _ = readMembers(dir, plan)
	s.Threads = plan.Threads
	board := Board{Swarm: s, Posts: []Post{}}
	byAgent := map[string]int{}
	err = Scan(filepath.Join(dir, "board.jsonl"), func(p Post) bool {
		byAgent[p.Agent]++
		if p.Seq <= after {
			return true
		}
		if limit > 0 && len(board.Posts) == limit {
			board.More = true
			return true
		}
		board.Posts = append(board.Posts, p)
		return true
	})
	for i := range board.Swarm.Members {
		board.Swarm.Members[i].Posts = byAgent[board.Swarm.Members[i].Name]
	}
	return board, err
}

// Scan hands each post of a board file to f, in order, until f says stop.
func Scan(file string, f func(Post) bool) error {
	fh, err := os.Open(file)
	if err != nil {
		return err
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 64*1024), maxLine)
	for sc.Scan() {
		var raw struct {
			Seq   int64  `json:"seq"`
			Agent string `json:"agent"`
			Kind  string `json:"kind"`
			Text  string `json:"text"`
			Time  string `json:"time"`
		}
		if json.Unmarshal(sc.Bytes(), &raw) != nil || raw.Seq <= 0 {
			continue
		}
		if !f(post(raw.Seq, raw.Agent, raw.Kind, raw.Text, raw.Time)) {
			return nil
		}
	}
	// A line too long to be a post ends the read: what came before it still stands.
	if errors.Is(sc.Err(), bufio.ErrTooLong) {
		return nil
	}
	return sc.Err()
}

func post(seq int64, agent, kind, text, at string) Post {
	p := Post{Seq: seq, Agent: agent, Kind: kind}
	// The board's time is the machine's own clock, with no zone.
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", at, time.Local); err == nil {
		p.At = t.UnixMilli()
	} else if t, err := time.Parse(time.RFC3339, at); err == nil {
		p.At = t.UnixMilli()
	}
	seen := map[string]bool{}
	for _, m := range mention.FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			p.Mentions = append(p.Mentions, m[1])
		}
	}
	refs := map[string]bool{}
	for _, m := range ref.FindAllStringSubmatch(text, -1) {
		if !refs[m[1]] {
			refs[m[1]] = true
			var n int64
			for _, c := range m[1] {
				n = n*10 + int64(c-'0')
			}
			p.Refs = append(p.Refs, n)
		}
	}
	text = events.ScrubText(text)
	if len(text) > MaxText {
		p.TextCut = len(text)
		cut := MaxText
		for cut > 0 && !utf8Start(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	p.Text = strings.ToValidUTF8(text, "\uFFFD")
	return p
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// lastSeq is the board's last post's seq, 0 for none.
func lastSeq(file string) int64 {
	var last int64
	_ = Scan(file, func(p Post) bool {
		last = max(last, p.Seq)
		return true
	})
	return last
}
