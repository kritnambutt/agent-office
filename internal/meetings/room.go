// Package meetings is the meeting room. A meeting seats 2–5 agents round
// the table, each with a role, and runs them through the rounds of its pattern: in each step every
// worker with a part gets it as a prompt, and the step is over when each of them has ended its turn
// with its part written to the file it names. Checking the files, not the talk, is what moves a
// meeting on. It ends when the output file is written, and stops early, saying why, when a worker
// won't write its part or when a worker leaves.
//
// Everyone at the table shares the meeting's own git worktree (in a git project). When it's done,
// the office commits the output there, or for a review panel posts it on the pull request. The
// workers stay at the table until the room is cleared or the next meeting is called.
package meetings

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/prompts"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/providers"
	"github.com/kritnambutt/hive-deck/internal/serial"
	"github.com/kritnambutt/hive-deck/internal/shared"
	"github.com/kritnambutt/hive-deck/internal/worktrees"
)

// Workers is what the meeting room needs from the floor's workers.
type Workers interface {
	DefaultProvider() string
	OfficeDefault() protocol.AgentChoice
	List() []protocol.WorkerInfo
	// Seat sits an agent at a chair of the meeting table, for the meeting, in its worktree.
	Seat(deskID, by, prompt, provider string, model *string, effort protocol.AgentEffort, meeting string, wt *protocol.MeetingWorktree, owner string) (protocol.WorkerInfo, string)
	Prompt(id, text, by string) string
	Write(id, data, by string)
	Kill(id string)
}

// Trees is git for the meeting's own worktree.
type Trees interface {
	Create(slug string) (worktrees.Made, string)
	Inspect(wt worktrees.Ref, landed string) protocol.WorktreeState
	Remove(wt worktrees.Ref, cleanup worktrees.Cleanup) string
	Owns(abs string) bool
}

// Events is how the room tells the office. They're called on a queue of the room's own, in order,
// never under its lock.
type Events struct {
	Update       func(protocol.MeetingState)
	Toast        func(text, level string)
	HiringPaused func() string
	// PostReview posts the review panel's review on its pull request: the review's URL.
	PostReview func(pr int, file, owner string) (string, error)
	// Prompt is one of the office's prompts as it has it now.
	Prompt func(id string) string
}

// Request is a meeting being called.
type Request struct {
	Pattern  protocol.MeetingPattern
	Prompt   string
	Title    string
	Output   string
	Roles    []string
	Parts    []string
	PR       int
	Issue    int
	Rounds   int
	Provider *string
	Model    *string
	Effort   *protocol.AgentEffort
}

const (
	pumpEvery = 3 * time.Second
	// startGrace: a part handed to a worker that sits ready this long without starting on it is
	// handed over again, once.
	startGrace   = 60 * time.Second
	previewChars = 6000
	pastMax      = 20
	promptMax    = 20_000
	roleMax      = 40
	partsMax     = 100
	// by is who the office types a meeting's prompts as.
	by = "the meeting room"
)

// nothing is what a red team or a reviewer writes when it has nothing to report.
var nothing = regexp.MustCompile(`(?i)^\W*no findings\b`)

// MeetingSeats are the chairs round the table, the head of it first.
var MeetingSeats = []string{"meeting-1", "meeting-2", "meeting-3", "meeting-4", "meeting-5"}

func ready(s protocol.WorkerStatus) bool { return s == "idle" || s == "done" }

type part struct {
	seat        int
	doing, file string
	ask         string
}

type Room struct {
	mu      sync.Mutex
	current *protocol.Meeting
	past    []protocol.MeetingRecord
	dir     string
	dataDir string
	file    string
	workers Workers
	trees   Trees
	ev      Events
	q       *serial.Queue
	stop    chan struct{}
	dirty   bool
	closing bool
	// readySince is when each handed-over part's worker was first seen ready without starting on it.
	readySince map[string]time.Time
}

// Open opens a floor's meeting room; trees is nil in a project that isn't a git checkout.
func Open(dir, dataDir string, workers Workers, trees Trees, ev Events) *Room {
	r := &Room{dir: dir, dataDir: dataDir, file: filepath.Join(dataDir, "meetings.json"), workers: workers, trees: trees, ev: ev,
		q: serial.New(), stop: make(chan struct{}), readySince: map[string]time.Time{}, past: []protocol.MeetingRecord{}}
	r.restore()
	go func() {
		t := time.NewTicker(pumpEvery)
		defer t.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-t.C:
				r.tick()
			}
		}
	}()
	return r
}

func nowMs() float64 { return float64(time.Now().UnixMilli()) }

// State is the room as everyone sees it.
func (r *Room) State() protocol.MeetingState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state()
}

func (r *Room) state() protocol.MeetingState {
	s := protocol.MeetingState{Past: slices.Clone(r.past)}
	if r.current != nil {
		m := *r.current
		m.Seats, m.Turns = slices.Clone(m.Seats), slices.Clone(m.Turns)
		s.Current = &m
	}
	return s
}

func (r *Room) toast(text, level string) {
	if r.ev.Toast != nil {
		r.q.Push(func() { r.ev.Toast(text, level) })
	}
}

func (r *Room) say(id string, vars map[string]string) string {
	text := ""
	if r.ev.Prompt != nil {
		text = r.ev.Prompt(id)
	}
	return prompts.Fill(text, vars)
}

func ptr[T any](v T) *T { return &v }

// Start calls a meeting. It says why it couldn't, or "" once everyone is sitting down. owner is the
// account calling it: the workers run on its sign-ins, and a review panel's review is posted as it.
func (r *Room) Start(req Request, calledBy, owner string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current != nil && r.current.Status == "running" {
		return "The meeting room is busy with “" + r.current.Title + "”: stop that meeting first"
	}
	p, ok := patterns[req.Pattern]
	if !ok {
		return "Unknown meeting pattern"
	}
	if r.ev.HiringPaused != nil {
		if paused := r.ev.HiringPaused(); paused != "" {
			return paused
		}
	}
	text := cut(strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(req.Prompt, "\r\n", "\n"), "\r", "\n")), promptMax)
	if text == "" {
		return "Say what the meeting is about"
	}
	// Nobody picked: the office's default worker, model and effort included.
	var provider string
	var model *string
	var effort *protocol.AgentEffort
	if req.Provider != nil {
		provider, model, effort = *req.Provider, req.Model, req.Effort
	} else {
		d := r.workers.OfficeDefault()
		provider, model, effort = string(d.Provider), d.Model, d.Effort
	}
	if !slices.Contains(shared.AgentProviders, provider) || (provider == "custom" && r.workers.DefaultProvider() != "custom") {
		return "Unknown agent provider"
	}
	if !providers.TakesModel(provider) || (model != nil && *model == "") {
		model = nil
	}
	eff := protocol.AgentEffort("")
	if effort != nil && providers.TakesEffort(provider) && slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, string(*effort)) {
		eff = *effort
	}
	if bad := providers.ValidateModel("agent", provider, model); bad != "" {
		return bad
	}
	if bad := providers.ValidateEffort("agent", provider, string(eff)); bad != "" {
		return bad
	}

	given := []string{}
	for _, role := range req.Roles {
		given = append(given, cut(strings.Join(strings.Fields(role), " "), roleMax))
	}
	count := len(given)
	if count == 0 {
		count = p.seats[2]
	}
	if count < p.seats[0] || count > min(p.seats[1], len(MeetingSeats)) {
		if p.seats[0] == p.seats[1] {
			return fmt.Sprintf("A %s meeting seats %d workers", p.label, p.seats[0])
		}
		return fmt.Sprintf("A %s meeting seats %d to %d workers", p.label, p.seats[0], p.seats[1])
	}
	roles := make([]string, count)
	for i := range roles {
		switch {
		case i < len(given) && given[i] != "":
			roles[i] = given[i]
		case i < len(p.roles):
			roles[i] = p.roles[i]
		default:
			roles[i] = fmt.Sprintf("Worker %d", i+1)
		}
	}
	roles = numbered(roles)

	if p.needs == "pr" && req.PR <= 0 {
		return "A review panel needs a pull request to review"
	}
	parts := []string{}
	for _, x := range req.Parts {
		if x = strings.TrimSpace(x); x != "" && len(parts) < partsMax {
			parts = append(parts, x)
		}
	}
	if p.needs == "parts" && len(parts) < count-1 {
		s := "s"
		if count == 2 {
			s = ""
		}
		return fmt.Sprintf("List at least %d part%s for the mappers, one per line (or seat fewer workers)", count-1, s)
	}
	rounds := req.Rounds
	if rounds <= 0 {
		rounds = p.rounds[2]
	}
	rounds = max(p.rounds[0], min(p.rounds[1], rounds))
	title := strings.Join(strings.Fields(req.Title), " ")
	if title == "" {
		if req.PR > 0 && req.Pattern == "review" {
			title = fmt.Sprintf("Review of PR #%d", req.PR)
		} else {
			title = firstLine(text)
		}
	}
	title = cut(title, 100)
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	slug := Slugify(title, 32)
	output := strings.TrimSpace(req.Output)
	if output == "" {
		output = p.output(slug, req.PR)
	}
	if bad := OutputProblem(output); bad != "" {
		return bad
	}

	// The last meeting's workers make room: they go home, and their worktree is tidied away after them.
	last := r.current
	if last != nil {
		r.dismiss(last)
	}
	for _, w := range r.workers.List() {
		if slices.Contains(MeetingSeats[:count], w.DeskId) {
			return "Someone is still sitting at the meeting table"
		}
	}

	var wt *protocol.MeetingWorktree
	if r.trees != nil {
		made, err := r.trees.Create("meeting-" + slug + "-" + id[:4])
		if err != "" {
			return err
		}
		wt = &protocol.MeetingWorktree{Path: made.Path, Branch: made.Branch, Base: made.Base}
		if made.From != "" {
			wt.From = ptr(made.From)
		}
		if made.Note != "" {
			r.toast("🌿 The meeting's worktree "+made.Note, "info")
		}
	}
	pv := protocol.AgentProvider(provider)
	m := &protocol.Meeting{
		Id: id, Pattern: req.Pattern, Title: title, Prompt: text, Output: output,
		Provider: &pv, Model: model, Rounds: float64(rounds), Round: 1, Step: 1, Turns: []protocol.MeetingTurn{},
		CostKnown: true, Status: "running", CalledBy: calledBy, StartedAt: nowMs(), Worktree: wt,
	}
	if eff != "" {
		m.Effort = &eff
	}
	for i, role := range roles {
		m.Seats = append(m.Seats, protocol.MeetingSeat{Role: role, DeskId: MeetingSeats[i]})
	}
	if p.needs == "parts" {
		m.Parts = parts
	}
	if req.PR > 0 {
		m.Pr = ptr(float64(req.PR))
	}
	if req.Issue > 0 {
		m.Issue = ptr(float64(req.Issue))
	}
	if owner != "" {
		m.Owner = ptr(owner)
	}
	// Without git, the notes go with the floor's other state.
	if wt != nil {
		m.Notes = NotesDir
	} else {
		m.Notes, _ = filepath.Rel(r.dir, filepath.Join(r.dataDir, "meetings", id))
	}
	_ = os.MkdirAll(filepath.Join(r.cwd(m), m.Notes), 0o755)
	first := r.plan(m, 1, 1)
	for i := range m.Seats {
		var mine *part
		for k := range first {
			if first[k].seat == i {
				mine = &first[k]
				break
			}
		}
		prompt := r.brief(m, i) + "\n\n"
		if mine != nil {
			prompt += r.ask(m, *mine)
		} else {
			prompt += r.say("meeting.wait", nil)
		}
		w, err := r.workers.Seat(m.Seats[i].DeskId, calledBy+" (meeting)", prompt, provider, model, eff, id, wt, owner)
		if err != "" {
			for _, s := range m.Seats {
				if s.WorkerId != nil {
					r.workers.Kill(*s.WorkerId)
				}
			}
			if wt != nil && r.trees != nil {
				go r.trees.Remove(worktrees.Ref{Path: wt.Path, Branch: wt.Branch, Base: wt.Base}, worktrees.All)
			}
			return err
		}
		m.Seats[i].WorkerId, m.Seats[i].WorkerName = ptr(w.Id), ptr(w.Name)
	}
	now := nowMs()
	for _, pt := range first {
		m.Turns = append(m.Turns, protocol.MeetingTurn{Seat: float64(pt.seat), Doing: pt.doing, File: pt.file, State: "sent", SentAt: ptr(now)})
	}
	if last != nil {
		r.archive(last)
	}
	r.current = m
	r.changed()
	ws := "s"
	if rounds == 1 {
		ws = ""
	}
	r.toast(fmt.Sprintf("🤝 %s called a %s meeting: “%s” (%d workers, %d round%s at most)", calledBy, p.label, title, count, rounds, ws), "info")
	return ""
}

// Stop stops the meeting that's running. Its workers stay at the table.
func (r *Room) Stop(who string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.current
	if m == nil || m.Status != "running" {
		return "No meeting is on"
	}
	r.halt(m, "stopped by "+who)
	return ""
}

// Clear sends the last meeting's workers home and clears the table.
func (r *Room) Clear(who string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.current
	if m == nil {
		return "Nobody is in the meeting room"
	}
	if m.Status == "running" {
		return "The meeting is still on: stop it first"
	}
	r.toast("🤝 "+who+" cleared the meeting room", "info")
	r.dismiss(m)
	r.archive(m)
	r.current = nil
	r.changed()
	return ""
}

// OnWorker: a worker changed. Cheap unless it's at the table.
// A floor's workers come back from the last office before its room is open: nil until then.
func (r *Room) OnWorker(info protocol.WorkerInfo) {
	if r == nil {
		return
	}
	r.mu.Lock()
	at := info.Meeting != nil && r.current != nil && *info.Meeting == r.current.Id
	r.mu.Unlock()
	if at {
		r.pump()
	}
}

func (r *Room) OnWorkerGone(id string) {
	r.mu.Lock()
	at := r.current != nil && slices.ContainsFunc(r.current.Seats, func(s protocol.MeetingSeat) bool { return s.WorkerId != nil && *s.WorkerId == id })
	r.mu.Unlock()
	if at {
		r.pump()
	}
}

func (r *Room) pump() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return
	}
	for r.run() {
	}
}

// Shutdown stops the room's clock and keeps where it was.
func (r *Room) Shutdown() {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.closing = true
	close(r.stop)
	r.persist()
	r.mu.Unlock()
	r.q.Close()
}

func (r *Room) tick() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return
	}
	if m := r.current; m != nil && m.Status == "running" && r.readPreview(m) {
		r.dirty = true
	}
	for r.run() {
	}
	if r.dirty {
		r.changed()
	}
}

// run moves the meeting along; it says whether to run again.
func (r *Room) run() bool {
	m := r.current
	if m == nil {
		return false
	}
	byID := map[string]protocol.WorkerInfo{}
	for _, w := range r.workers.List() {
		byID[w.Id] = w
	}
	if r.tally(m, byID) {
		r.dirty = true
	}
	if m.Status != "running" {
		// Everyone went home one by one: tidy the worktree away after them.
		gone := !slices.ContainsFunc(m.Seats, func(s protocol.MeetingSeat) bool {
			_, here := byID[deref(s.WorkerId)]
			return s.WorkerId != nil && here
		})
		if (m.Cleared == nil || !*m.Cleared) && gone {
			r.dismiss(m)
		}
		return false
	}
	for _, s := range m.Seats {
		w, ok := byID[deref(s.WorkerId)]
		if s.WorkerId == nil || !ok {
			name := "its worker"
			if s.WorkerName != nil {
				name = *s.WorkerName
			}
			r.halt(m, fmt.Sprintf("the %s (%s) was sent home", s.Role, name))
			return false
		}
		if w.Status == "exited" {
			r.halt(m, fmt.Sprintf("the %s's agent (%s) exited", s.Role, w.Name))
			return false
		}
	}
	changed := false
	for i := range m.Turns {
		t := &m.Turns[i]
		changed = r.advance(m, t, byID[*m.Seats[int(t.Seat)].WorkerId]) || changed
		if m.Status != "running" {
			return false
		}
	}
	again := false
	if !slices.ContainsFunc(m.Turns, func(t protocol.MeetingTurn) bool { return t.State != "done" }) {
		r.next(m)
		changed, again = true, true
	}
	if changed {
		r.changed()
	}
	return again
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func turnKey(m *protocol.Meeting, t *protocol.MeetingTurn) string {
	return fmt.Sprint(m.Id, m.Round, m.Step, t.Seat)
}

func (r *Room) partFor(m *protocol.Meeting, seat int) *part {
	for _, p := range r.plan(m, int(m.Round), int(m.Step)) {
		if p.seat == seat {
			return &p
		}
	}
	return nil
}

// advance moves one worker's part along. It says whether anything changed.
func (r *Room) advance(m *protocol.Meeting, t *protocol.MeetingTurn, w protocol.WorkerInfo) bool {
	now := time.Now()
	seat := m.Seats[int(t.Seat)]
	key := turnKey(m, t)
	switch t.State {
	case "waiting":
		if !ready(w.Status) {
			return false
		}
		p := r.partFor(m, int(t.Seat))
		if p == nil || r.workers.Prompt(w.Id, r.ask(m, *p), by) != "" {
			return false
		}
		t.State, t.SentAt = "sent", ptr(nowMs())
		return true
	case "sent":
		if w.Status == "working" {
			t.State = "working"
			delete(r.readySince, key)
			return true
		}
		if !ready(w.Status) {
			delete(r.readySince, key)
			return false
		}
		// Written without our seeing it work (the office restarted in between): that counts.
		if r.written(m, t) {
			t.State = "done"
			return true
		}
		since, ok := r.readySince[key]
		if !ok {
			since = now
			r.readySince[key] = since
		}
		if now.Sub(since) < startGrace {
			return false
		}
		if t.Retried != nil && *t.Retried {
			r.halt(m, fmt.Sprintf("the %s (%s) never started on its part of round %v", seat.Role, deref(seat.WorkerName), m.Round))
			return true
		}
		t.Retried = ptr(true)
		delete(r.readySince, key)
		if p := r.partFor(m, int(t.Seat)); p != nil {
			r.workers.Prompt(w.Id, r.ask(m, *p), by)
		}
		return true
	case "working":
		if !ready(w.Status) {
			return false
		}
		if r.written(m, t) {
			t.State = "done"
			return true
		}
		if t.Retried != nil && *t.Retried {
			if r.isLast(m, int(m.Round)) && t.File == m.Output {
				r.halt(m, fmt.Sprintf("reached its round limit without writing %s: the %s ended the last round without it", m.Output, seat.Role))
			} else {
				r.halt(m, fmt.Sprintf("the %s (%s) ended round %v without writing %s", seat.Role, deref(seat.WorkerName), m.Round, t.File))
			}
			return true
		}
		t.Retried = ptr(true)
		delete(r.readySince, key)
		r.workers.Prompt(w.Id, r.say("meeting.nudge", map[string]string{"file": filepath.Join(r.cwd(m), t.File)}), by)
		t.State = "sent"
		return true
	}
	return false
}

func turnsOf(ps []part, state string) []protocol.MeetingTurn {
	out := []protocol.MeetingTurn{}
	for _, p := range ps {
		out = append(out, protocol.MeetingTurn{Seat: float64(p.seat), Doing: p.doing, File: p.file, State: state})
	}
	return out
}

// next: every part of the step is written. On to the next step, the next round, or the end.
func (r *Room) next(m *protocol.Meeting) {
	// Red / blue: the red team found nothing more to fix, so blue writes it up this round.
	if m.Pattern == "redblue" && m.Step == 1 && len(m.Turns) > 0 && nothing.MatchString(r.head(m, m.Turns[0].File)) {
		m.LastRound = ptr(m.Round)
	}
	if more := r.plan(m, int(m.Round), int(m.Step)+1); more != nil {
		m.Step++
		m.Turns = turnsOf(more, "waiting")
		return
	}
	if r.isLast(m, int(m.Round)) {
		r.finish(m)
		return
	}
	m.Round++
	m.Step = 1
	m.Turns = turnsOf(r.plan(m, int(m.Round), 1), "waiting")
}

func (r *Room) isLast(m *protocol.Meeting, round int) bool {
	return float64(round) >= m.Rounds || (m.LastRound != nil && *m.LastRound == float64(round))
}

// finish: the output is written. It's committed on the meeting's branch, or the review is posted
// on its pull request.
func (r *Room) finish(m *protocol.Meeting) {
	m.Status = "done"
	m.FinishedAt = ptr(nowMs())
	m.Turns = []protocol.MeetingTurn{}
	r.readPreview(m)
	r.keepNotes(m)
	p := patterns[m.Pattern]
	r.toast(fmt.Sprintf("🤝 The %s meeting on “%s” is done: it wrote %s", p.label, m.Title, m.Output), "info")
	cwd := r.cwd(m)
	switch {
	case m.Pattern == "review" && m.Pr != nil && r.ev.PostReview != nil:
		pr, file, owner := int(*m.Pr), filepath.Join(cwd, m.Output), deref(m.Owner)
		go func() {
			url, err := r.ev.PostReview(pr, file, owner)
			r.mu.Lock()
			defer r.mu.Unlock()
			if err != nil {
				m.Review = &protocol.MeetingReview{Error: ptr(err.Error())}
				r.toast(fmt.Sprintf("Couldn't post the panel's review on PR #%d: %s", pr, err.Error()), "warn")
			} else {
				m.Review = &protocol.MeetingReview{Url: ptr(url)}
				r.toast(fmt.Sprintf("🔍 Posted the panel's review on PR #%d", pr), "info")
			}
			r.changed()
		}()
	case m.Worktree != nil:
		message := fmt.Sprintf("%s\n\n%s meeting in Agent Office, called by %s. Output: %s", m.Title, p.label, m.CalledBy, m.Output)
		notes, branch, output := m.Notes, m.Worktree.Branch, m.Output
		go func() {
			sha, err := commitAll(cwd, message, notes)
			r.mu.Lock()
			defer r.mu.Unlock()
			if err != nil {
				r.toast(fmt.Sprintf("Couldn't commit %s on %s: %s", output, branch, worktrees.GitError(err)), "warn")
			} else if sha != "" {
				m.Commit = ptr(sha)
			}
			r.changed()
		}()
	}
}

// halt stops the meeting short, saying why. Whoever is still busy is told to stop (Esc).
func (r *Room) halt(m *protocol.Meeting, reason string) {
	if m.Status != "running" {
		return
	}
	m.Status, m.Reason, m.FinishedAt = "stopped", ptr(reason), ptr(nowMs())
	busy := map[string]bool{}
	for _, w := range r.workers.List() {
		if w.Status == "working" || w.Status == "needs_input" {
			busy[w.Id] = true
		}
	}
	for _, s := range m.Seats {
		if s.WorkerId != nil && busy[*s.WorkerId] {
			r.workers.Write(*s.WorkerId, "\x1b", by)
		}
	}
	r.readPreview(m)
	r.keepNotes(m)
	r.toast(fmt.Sprintf("⛔ The meeting on “%s” stopped in round %v: %s", m.Title, m.Round, reason), "warn")
	r.changed()
}

// dismiss sends a meeting's workers home, then tidies its worktree away (in the background): the
// branch stays when the output was committed on it, and everything stays when something is left
// uncommitted. r.mu is held.
func (r *Room) dismiss(m *protocol.Meeting) {
	if m.Cleared != nil && *m.Cleared {
		return
	}
	m.Cleared = ptr(true)
	here := map[string]bool{}
	for _, w := range r.workers.List() {
		here[w.Id] = true
	}
	for _, s := range m.Seats {
		if s.WorkerId != nil && here[*s.WorkerId] {
			r.workers.Kill(*s.WorkerId)
		}
	}
	wt := m.Worktree
	if wt == nil || r.trees == nil {
		r.persist()
		return
	}
	cwd, notes, title := r.cwd(m), m.Notes, m.Title
	var leftovers []string
	leftovers = append(leftovers, notes)
	if m.Pattern == "review" {
		leftovers = append(leftovers, m.Output)
	}
	ref := worktrees.Ref{Path: wt.Path, Branch: wt.Branch, Base: wt.Base}
	go func() {
		// Kept with the floor's state already (keepNotes): the notes, and a review panel's review,
		// which is on the pull request now, go, so they don't count as work left behind.
		for _, l := range leftovers {
			if abs := filepath.Join(cwd, l); r.trees.Owns(abs) {
				os.RemoveAll(abs)
			}
		}
		state := r.trees.Inspect(ref, "")
		if state.Error != nil || state.Dirty > 0 {
			why := ""
			if state.Error != nil {
				why = *state.Error
			} else if state.Dirty == 1 {
				why = "1 uncommitted change"
			} else {
				why = fmt.Sprintf("%v uncommitted changes", state.Dirty)
			}
			r.toast(fmt.Sprintf("Kept the “%s” meeting's worktree and branch %s: %s", title, ref.Branch, why), "info")
		} else {
			cleanup := worktrees.All
			if state.Ahead > 0 {
				cleanup = worktrees.Worktree
			}
			if err := r.trees.Remove(ref, cleanup); err != "" {
				r.toast("Couldn't tidy away the meeting's worktree: "+err, "warn")
			}
		}
		r.mu.Lock()
		r.persist()
		r.mu.Unlock()
	}()
}

// archive puts a finished meeting on the list of earlier ones.
func (r *Room) archive(m *protocol.Meeting) {
	past := []protocol.MeetingRecord{record(m, nowMs())}
	for _, x := range r.past {
		if x.Id != m.Id {
			past = append(past, x)
		}
	}
	r.past = past[:min(len(past), pastMax)]
}

// tally adds up what the workers at the table have used. It says whether that changed.
func (r *Room) tally(m *protocol.Meeting, byID map[string]protocol.WorkerInfo) bool {
	tokens, cost, known := 0.0, 0.0, true
	for i := range m.Seats {
		s := &m.Seats[i]
		// A worker sent home took its figures with it: keep the last ones seen.
		if w, ok := byID[deref(s.WorkerId)]; ok && s.WorkerId != nil && w.Usage != nil {
			u := w.Usage
			t := u.Input + u.Output + u.CacheWrite + u.CacheRead
			if u.Reasoning != nil {
				t += *u.Reasoning
			}
			if u.TotalTokens != nil {
				t = *u.TotalTokens
			}
			s.Tokens = ptr(t)
			noCost := w.Provider != nil && *w.Provider == "codex" // the providers that report no cost
			if (u.CostKnown != nil && !*u.CostKnown) || (noCost && (u.CostKnown == nil || !*u.CostKnown)) {
				s.Cost = nil
			} else {
				s.Cost = ptr(u.Cost)
			}
		}
		if s.Tokens != nil {
			tokens += *s.Tokens
			if *s.Tokens != 0 && s.Cost == nil {
				known = false
			}
		}
		if s.Cost != nil {
			cost += *s.Cost
		}
	}
	if tokens == m.Tokens && cost == m.Cost && known == m.CostKnown {
		return false
	}
	m.Tokens, m.Cost, m.CostKnown = tokens, cost, known
	return true
}

// --- The patterns ---------------------------------------------------------------------------

var how = map[protocol.MeetingPattern]string{
	"debate":    "Round 1: everyone proposes an answer. Each round after that until the last: everyone reads the others' latest notes, critiques them and revises their own. Last round: the %s writes the decision.",
	"lead":      "Round 1: the %s splits the task into a part for each of the others and writes the plan. Round 2: each of them does their part. Round 3: the %s merges the work, checks it and writes it up.",
	"mapreduce": "Round 1: each mapper does the task over its own parts. Round 2: the %s combines what they found into one result.",
	"redblue":   "Each round the Red team attacks the change (bugs, security holes, edge cases) and the Blue team fixes what holds up. The %s writes it all up in the last round, which comes early if Red finds nothing more.",
	"review":    "Round 1: each reviewer reviews the pull request through their own lens. Round 2: the %s merges the reviews into one, which the office posts on the pull request.",
}

// brief is what every worker is told when it sits down, ahead of its first part.
func (r *Room) brief(m *protocol.Meeting, i int) string {
	p := patterns[m.Pattern]
	others := []string{}
	for j, s := range m.Seats {
		if j != i {
			others = append(others, "the "+s.Role)
		}
	}
	head := m.Seats[0].Role
	h := strings.ReplaceAll(how[m.Pattern], "%s", head)
	var where string
	switch {
	case m.Worktree == nil:
		where = "You're in the project's folder, which other people use too: don't commit, push or switch branches."
	case m.Pattern == "review":
		and := ""
		if i == 0 {
			and = " and " + m.Output
		}
		where = "This is a review: don't change, commit or push anything in the checkout. The only files you write are your notes" + and + "."
	default:
		where = "You all share one git worktree, on the branch " + m.Worktree.Branch + ". Don't commit, push or switch branches: when the meeting is over, the office commits " + m.Output + ", with whatever else was changed, there."
	}
	// The worktree sits inside the project's own folder, where a search can wander off to.
	if m.Worktree != nil {
		where += " The whole project is checked out in your working directory: read and write files there, by paths inside it, and never in a folder above it."
	}
	vars := map[string]string{
		"title": m.Title, "role": m.Seats[i].Role, "pattern": p.label, "others": list(others), "how": h, "about": m.Prompt,
		"cwd": r.cwd(m), "notes": filepath.Join(r.cwd(m), m.Notes), "output": m.Output, "outputPath": filepath.Join(r.cwd(m), m.Output),
		"rounds": roundsWord(int(m.Rounds)), "where": where, "pullRequest": "", "issue": "",
	}
	if m.Pr != nil {
		vars["pullRequest"] = fmt.Sprintf("The pull request is #%v: read it with gh pr view %v and gh pr diff %v.", *m.Pr, *m.Pr, *m.Pr)
	}
	if m.Issue != nil {
		vars["issue"] = fmt.Sprintf("It comes from GitHub issue #%v: gh issue view %v --comments.", *m.Issue, *m.Issue)
	}
	return r.say("meeting.brief", vars)
}

// ask is a part, as the prompt that hands it over.
func (r *Room) ask(m *protocol.Meeting, p part) string {
	return fmt.Sprintf("Round %v of %v, %s. %s", m.Round, m.Rounds, p.doing, p.ask)
}

// plan is the parts of step step of round round, or nil when that round has no such step.
func (r *Room) plan(m *protocol.Meeting, round, step int) []part {
	n := len(m.Seats)
	// Parts name their files by full path: a worktree sits inside the project's own folder, and an
	// agent can take a relative path to be the project's.
	A := func(rel string) string { return filepath.Join(r.cwd(m), rel) }
	note := func(rd, i int) string {
		return fmt.Sprintf("%s/r%d-%d-%s.md", m.Notes, rd, i+1, Slugify(m.Seats[i].Role, 24))
	}
	notes := func(rd int, seats []int) string {
		out := []string{}
		for _, i := range seats {
			out = append(out, A(note(rd, i)))
		}
		return strings.Join(out, ", ")
	}
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	last := r.isLast(m, round)
	role := func(i int) string { return m.Seats[i].Role }
	switch m.Pattern {
	case "debate":
		if step > 1 {
			return nil
		}
		if last {
			return []part{{0, "writing the decision", m.Output, r.say("meeting.debate.decide", map[string]string{"notes": A(m.Notes), "lastNotes": notes(round-1, all), "output": A(m.Output)})}}
		}
		out := []part{}
		for _, i := range all {
			if round == 1 {
				out = append(out, part{i, "proposing", note(1, i), r.say("meeting.debate.propose", map[string]string{"role": role(i), "file": A(note(1, i))})})
			} else {
				theirs := slices.DeleteFunc(slices.Clone(all), func(j int) bool { return j == i })
				out = append(out, part{i, "critiquing", note(round, i), r.say("meeting.debate.critique", map[string]string{"previousRound": fmt.Sprint(round - 1), "theirNotes": notes(round-1, theirs), "file": A(note(round, i))})})
			}
		}
		return out
	case "lead":
		team := all[1:]
		if step > 1 {
			return nil
		}
		plan := m.Notes + "/plan.md"
		switch round {
		case 1:
			parts := fmt.Sprintf("%d parts", len(team))
			if len(team) == 1 {
				parts = "1 part"
			}
			names := []string{}
			for _, i := range team {
				names = append(names, "the "+role(i))
			}
			return []part{{0, "planning", plan, r.say("meeting.lead.plan", map[string]string{"parts": parts, "team": list(names), "exampleRole": role(team[0]), "file": A(plan)})}}
		case 2:
			out := []part{}
			for _, i := range team {
				out = append(out, part{i, "doing their part", note(2, i), r.say("meeting.lead.part", map[string]string{"plan": A(plan), "role": role(i), "lead": role(0), "file": A(note(2, i))})})
			}
			return out
		}
		return []part{{0, "merging the work", m.Output, r.say("meeting.lead.merge", map[string]string{"reports": notes(2, team), "output": A(m.Output)})}}
	case "mapreduce":
		if step > 1 {
			return nil
		}
		mappers := all[1:]
		if round == 1 {
			out := []part{}
			for k, i := range mappers {
				mine := []string{}
				for j, x := range m.Parts {
					if j%len(mappers) == k {
						mine = append(mine, "- "+x)
					}
				}
				out = append(out, part{i, "mapping", note(1, i), r.say("meeting.mapreduce.map", map[string]string{"parts": strings.Join(mine, "\n"), "file": A(note(1, i))})})
			}
			return out
		}
		return []part{{0, "reducing", m.Output, r.say("meeting.mapreduce.reduce", map[string]string{"results": notes(1, mappers), "output": A(m.Output)})}}
	case "redblue":
		blue, red := 0, 1
		redNote := fmt.Sprintf("%s/r%d-red.md", m.Notes, round)
		blueNote := fmt.Sprintf("%s/r%d-blue.md", m.Notes, round)
		if step == 1 {
			before := ""
			if round > 1 {
				before = fmt.Sprintf(" The Blue team's fixes from round %d are in %s: check them first, then keep looking.", round-1, A(fmt.Sprintf("%s/r%d-blue.md", m.Notes, round-1)))
			}
			return []part{{red, "attacking", redNote, r.say("meeting.redblue.attack", map[string]string{"previousFixes": before, "file": A(redNote)})}}
		}
		if step > 2 {
			return nil
		}
		if m.LastRound != nil && *m.LastRound == float64(round) {
			return []part{{blue, "writing it up", m.Output, r.say("meeting.redblue.writeup", map[string]string{"findings": A(redNote), "notes": A(m.Notes), "output": A(m.Output)})}}
		}
		wrap, doing, file := "", "fixing", blueNote
		if last {
			wrap = fmt.Sprintf(" This is the last round: once you've fixed things, also write %s: every finding from every round (%s/), what was fixed and how, and what's still open. That file is the meeting's output.", A(m.Output), A(m.Notes))
			doing, file = "fixing and writing it up", m.Output
		}
		return []part{{blue, doing, file, r.say("meeting.redblue.fix", map[string]string{"findings": A(redNote), "file": A(blueNote), "lastRound": wrap, "output": A(m.Output)})}}
	case "review":
		if step > 1 {
			return nil
		}
		pr := ""
		if m.Pr != nil {
			pr = fmt.Sprint(*m.Pr)
		}
		if round == 1 {
			out := []part{}
			for _, i := range all {
				out = append(out, part{i, "reviewing", note(1, i), r.say("meeting.review.review", map[string]string{"pr": pr, "role": role(i), "file": A(note(1, i))})})
			}
			return out
		}
		example := "Security"
		if n > 1 {
			example = role(1)
		}
		return []part{{0, "writing the review", m.Output, r.say("meeting.review.combine", map[string]string{"findings": notes(1, all), "exampleRole": example, "output": A(m.Output)})}}
	}
	return nil
}

// --- Files ----------------------------------------------------------------------------------

func (r *Room) cwd(m *protocol.Meeting) string {
	if m.Worktree != nil {
		return filepath.Join(r.dir, m.Worktree.Path)
	}
	return r.dir
}

// written says whether a part's file is there, with something in it, written since it was handed over.
func (r *Room) written(m *protocol.Meeting, t *protocol.MeetingTurn) bool {
	st, err := os.Stat(filepath.Join(r.cwd(m), t.File))
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return false
	}
	sent := 0.0
	if t.SentAt != nil {
		sent = *t.SentAt
	}
	return float64(st.ModTime().UnixMilli()) >= sent-2000
}

// head is the first line of a notes file with something on it ("" when there's no such file).
func (r *Room) head(m *protocol.Meeting, file string) string {
	if file == "" {
		return ""
	}
	text, err := readStart(filepath.Join(r.cwd(m), file), 400)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) != "" {
			return l
		}
	}
	return ""
}

// readPreview reads what's written of the output so far, for the board in the room. It says
// whether that changed.
func (r *Room) readPreview(m *protocol.Meeting) bool {
	var text *string
	if s, err := readStart(filepath.Join(r.cwd(m), m.Output), previewChars*2); err == nil {
		s = cut(s, previewChars)
		text = &s
	}
	if (text == nil) == (m.Preview == nil) && (text == nil || *text == *m.Preview) {
		return false
	}
	m.Preview = text
	return true
}

// keepNotes copies the meeting's notes and output next to the floor's other state, where they
// outlive its worktree.
func (r *Room) keepNotes(m *protocol.Meeting) {
	to := filepath.Join(r.dataDir, "meetings", m.Id)
	from := filepath.Join(r.cwd(m), m.Notes)
	if abs, _ := filepath.Abs(from); abs != to {
		if _, err := os.Stat(from); err == nil {
			_ = copyDir(from, to)
		}
	}
	out := filepath.Join(r.cwd(m), m.Output)
	if b, err := os.ReadFile(out); err == nil {
		_ = os.MkdirAll(to, 0o755)
		_ = os.WriteFile(filepath.Join(to, "output-"+filepath.Base(m.Output)), b, 0o644)
	}
}

func copyDir(from, to string) error {
	return filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

func (r *Room) changed() {
	r.dirty = false
	r.persist()
	if r.ev.Update != nil {
		s := r.state()
		r.q.Push(func() { r.ev.Update(s) })
	}
}

func (r *Room) persist() {
	b, err := json.MarshalIndent(struct {
		Current *protocol.Meeting        `json:"current"`
		Past    []protocol.MeetingRecord `json:"past"`
	}{r.current, r.past}, "", "  ")
	if err == nil {
		_ = os.WriteFile(r.file, b, 0o600)
	}
}

func (r *Room) restore() {
	b, err := os.ReadFile(r.file)
	if err != nil {
		return
	}
	var saved struct {
		Current *protocol.Meeting        `json:"current"`
		Past    []protocol.MeetingRecord `json:"past"`
	}
	if json.Unmarshal(b, &saved) != nil {
		return // corrupt state file: an empty room
	}
	for _, x := range saved.Past {
		if x.Id != "" && len(r.past) < pastMax {
			r.past = append(r.past, x)
		}
	}
	// The workers at the table outlive a restart of the office, so a meeting carries on where it was.
	if m := saved.Current; m != nil && m.Id != "" && m.Seats != nil && m.Turns != nil {
		if _, ok := patterns[m.Pattern]; ok {
			r.current = m
		}
	}
}

// commitAll commits everything in a checkout but leaveOut (the notes): the commit's short hash, or
// "" when there was nothing to commit.
func commitAll(cwd, message, leaveOut string) (string, error) {
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = cwd
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	if _, err := git("add", "-A", "--", ".", ":(exclude)"+leaveOut); err != nil {
		return "", err
	}
	if names, err := git("diff", "--cached", "--name-only"); err != nil || names == "" {
		return "", err
	}
	if _, err := git("commit", "-q", "-m", message); err != nil {
		return "", err
	}
	return git("rev-parse", "--short", "HEAD")
}

// readStart is the start of a file, at most n bytes of it, without a character cut in two.
func readStart(file string, n int) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, n)
	k, _ := f.Read(buf)
	return strings.TrimRight(strings.ToValidUTF8(string(buf[:k]), "\uFFFD"), "\uFFFD"), nil
}

// numbered numbers roles that repeat, so each worker at the table has one of its own.
func numbered(roles []string) []string {
	count, seen := map[string]int{}, map[string]int{}
	for _, r := range roles {
		count[strings.ToLower(r)]++
	}
	out := make([]string, len(roles))
	for i, r := range roles {
		k := strings.ToLower(r)
		if count[k] < 2 {
			out[i] = r
			continue
		}
		seen[k]++
		out[i] = fmt.Sprintf("%s %d", r, seen[k])
	}
	return out
}

// list is "a", "a and b", "a, b and c".
func list(xs []string) string {
	if len(xs) < 2 {
		if len(xs) == 0 {
			return ""
		}
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
