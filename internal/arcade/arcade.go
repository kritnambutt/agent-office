// Package arcade is the office's side of the arcade cabinet on every floor (src/server/cabinet.ts):
// it starts every game, follows each one frame by frame and puts the scores on the building's
// high-score table itself, so a browser can't post a score it didn't play for.
package arcade

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	WellCols   = 10
	WellRows   = 20
	ScoresKept = 10
	scoreMax   = 99_999_999

	// PiecesPerSecond is the fastest a player lands pieces over all their games, and PieceBurst how
	// many more they can land in a burst on top of that.
	PiecesPerSecond = 2.5
	PieceBurst      = 10
	// GameBurst is the new games a player can start in a row that go on the table, and GameEvery how
	// often another one can after that.
	GameBurst = 3
	GameEvery = 20 * time.Second
	// DropPoints is the most a piece scores on its way down.
	DropPoints = 3 * (WellRows + 2)
	// RecordEvery is how often, at most, the table changes.
	RecordEvery = 2 * time.Second
	gamesKept   = 100
	playersKept = 256
)

// ClearPoints are the points for clearing 1–4 lines at once, times the level they're cleared on.
var ClearPoints = [5]float64{0, 100, 300, 500, 800}

// LevelFor is the level a game is on with lines cleared: up one every ten, to 99.
func LevelFor(lines float64) float64 { return math.Min(99, 1+math.Floor(lines/10)) }

var (
	cellsRe = regexp.MustCompile(`^[0-8]{200}$`)
	gameRe  = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
	colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

func integer(v any, lo, hi float64) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && f == math.Trunc(f) && f >= lo && f <= hi
}

// CheckFrame is a frame a browser sent, if it is one.
func CheckFrame(raw any) (protocol.CabinetFrame, bool) {
	f, _ := raw.(map[string]any)
	cells, _ := f["cells"].(string)
	next, a := integer(f["next"], 1, 7)
	hold, b := integer(f["hold"], 0, 7)
	score, c := integer(f["score"], 0, scoreMax)
	lines, d := integer(f["lines"], 0, scoreMax)
	level, e := integer(f["level"], 1, 99)
	pieces, g := integer(f["pieces"], 0, scoreMax)
	state, _ := f["state"].(string)
	if !cellsRe.MatchString(cells) || !a || !b || !c || !d || !e || !g || (state != "play" && state != "paused" && state != "over") {
		return protocol.CabinetFrame{}, false
	}
	return protocol.CabinetFrame{Cells: cells, Next: next, Hold: hold, Score: score, Lines: lines, Level: level, Pieces: pieces, State: protocol.PlayState(state)}, true
}

// clearPointsFor is the most lines lines can score, cleared by pieces pieces landing after before
// lines: each landing clears up to four at once. -Inf if that many pieces can't clear that many.
func clearPointsFor(before, lines, pieces float64) float64 {
	if lines == 0 {
		return 0
	}
	if lines > pieces*4 {
		return math.Inf(-1)
	}
	n := int(lines)
	most := make([]float64, n+1)
	for i := 1; i <= n; i++ {
		most[i] = math.Inf(-1)
	}
	best := math.Inf(-1)
	for landings := 1; landings <= int(math.Min(pieces, lines)); landings++ {
		was := most
		most = make([]float64, n+1)
		for i := range most {
			m := math.Inf(-1)
			for k := 1; k <= min(4, i); k++ {
				m = math.Max(m, was[i-k]+ClearPoints[k]*LevelFor(before+float64(i-k)))
			}
			most[i] = m
		}
		best = math.Max(best, most[n])
	}
	return best
}

// ---- The table ------------------------------------------------------------------------------

// HighScores is the building's high-score table, saved in arcade.json.
type HighScores struct {
	list []protocol.HighScore
	file string
}

func byScore(a, b protocol.HighScore) int {
	if a.Score != b.Score {
		if a.Score > b.Score {
			return -1
		}
		return 1
	}
	switch {
	case a.At < b.At:
		return -1
	case a.At > b.At:
		return 1
	}
	return 0
}

func OpenHighScores(dataDir string) *HighScores {
	h := &HighScores{list: []protocol.HighScore{}, file: filepath.Join(dataDir, "arcade.json")}
	b, err := os.ReadFile(h.file)
	if err != nil {
		return h
	}
	var saved []map[string]any
	if json.Unmarshal(b, &saved) != nil {
		return h
	}
	for _, e := range saved {
		game, _ := e["game"].(string)
		score, a := integer(e["score"], 0, scoreMax)
		lines, b := integer(e["lines"], 0, scoreMax)
		level, c := integer(e["level"], 1, 99)
		name, _ := e["name"].(string)
		at, d := e["at"].(float64)
		if !gameRe.MatchString(game) || !a || !b || !c || name == "" || !d {
			continue
		}
		color, _ := e["color"].(string)
		if !colorRe.MatchString(color) {
			color = "#4f86f7"
		}
		h.list = append(h.list, protocol.HighScore{Game: game, Name: cut(name, 24), Color: color, Score: score, Lines: lines, Level: level, At: at})
	}
	slices.SortStableFunc(h.list, byScore)
	if len(h.list) > ScoresKept {
		h.list = h.list[:ScoresKept]
	}
	return h
}

// Top is the table, best first.
func (h *HighScores) Top() []protocol.HighScore { return append([]protocol.HighScore{}, h.list...) }

// Record puts games' scores as they stand on the table, saved together. Each goes on if it's good
// enough, and the same game again only ever raises its own score. It says whether the table
// changed, and which game just took first place from another one, if one did.
func (h *HighScores) Record(scores ...protocol.HighScore) (bool, *protocol.HighScore) {
	var leader string
	if len(h.list) > 0 {
		leader = h.list[0].Game
	}
	next, changed := h.list, false
	for _, s := range scores {
		i := slices.IndexFunc(next, func(e protocol.HighScore) bool { return e.Game == s.Game })
		if s.Score <= 0 || (i >= 0 && (next[i].Name != s.Name || s.Score <= next[i].Score)) {
			continue
		}
		after := slices.Clone(next)
		if i >= 0 {
			after = slices.Delete(after, i, i+1)
		}
		s.At = float64(time.Now().UnixMilli())
		after = append(after, s)
		slices.SortStableFunc(after, byScore)
		if len(after) > ScoresKept {
			after = after[:ScoresKept]
		}
		if slices.ContainsFunc(after, func(e protocol.HighScore) bool { return e.Game == s.Game }) {
			next, changed = after, true
		}
	}
	if !changed {
		return false, nil
	}
	h.list = next
	b, _ := json.MarshalIndent(h.list, "", "  ")
	_ = os.WriteFile(h.file, b, 0o600)
	if next[0].Game != leader && slices.ContainsFunc(scores, func(s protocol.HighScore) bool { return s.Game == next[0].Game }) {
		first := next[0]
		return true, &first
	}
	return true, nil
}

// ---- Allowances -----------------------------------------------------------------------------

// allowance is something a player can only do so often: burst times in a row, and then again as it
// comes back at perSecond, kept under each thing they go by.
type allowance struct {
	burst, perSecond float64
	used             map[string]struct {
		left float64
		at   time.Time
	}
}

func newAllowance(burst, perSecond float64) *allowance {
	return &allowance{burst: burst, perSecond: perSecond, used: map[string]struct {
		left float64
		at   time.Time
	}{}}
}

func (a *allowance) leftAt(key string, now time.Time) float64 {
	u, ok := a.used[key]
	if !ok {
		return a.burst
	}
	return math.Min(a.burst, u.left+now.Sub(u.at).Seconds()*a.perSecond)
}

func (a *allowance) left(keys []string) float64 {
	now := time.Now()
	m := math.Inf(1)
	for _, k := range keys {
		m = math.Min(m, a.leftAt(k, now))
	}
	return m
}

func (a *allowance) take(keys []string, n float64) {
	if n == 0 {
		return
	}
	now := time.Now()
	for _, k := range keys {
		a.used[k] = struct {
			left float64
			at   time.Time
		}{a.leftAt(k, now) - n, now}
	}
	if len(a.used) > playersKept {
		for k := range a.used {
			if a.leftAt(k, now) >= a.burst {
				delete(a.used, k)
			}
		}
	}
}

// ---- Games ------------------------------------------------------------------------------------

// Player is whose game it is (an account, or a name on the shared password) and how it shows on
// the table; Connection is what it's played over.
type Player struct {
	Owner, Name, Color, Connection string
}

type game struct {
	Player
	id                                 string
	keys                               []string
	score, lines, level, pieces, clear float64
	playing, counts                    bool
	offered                            float64
	seq                                int
}

type pending struct {
	score protocol.HighScore
	floor string
}

// Verdict is what the office made of a frame.
type Verdict int

const (
	OK Verdict = iota
	// Void: it didn't add up, and its game is off the table for good.
	Void
	// None: there's no game of theirs to follow.
	None
)

// Arcade follows every game. It has a lock of its own, as its scores go on the table on a timer.
type Arcade struct {
	mu         sync.Mutex
	table      *HighScores
	games      map[string]*game
	seq        int
	pending    map[string]pending
	order      []string
	pieces     *allowance
	starts     *allowance
	timer      *time.Timer
	recordedAt time.Time
	// changed hears that the table changed, and of a game that just took first place and the floor
	// it was played on. Called with nothing locked.
	changed func(first *protocol.HighScore, floor string)
}

func New(table *HighScores, changed func(first *protocol.HighScore, floor string)) *Arcade {
	return &Arcade{table: table, games: map[string]*game{}, pending: map[string]pending{}, pieces: newAllowance(PieceBurst, PiecesPerSecond), starts: newAllowance(GameBurst, 1/GameEvery.Seconds()), changed: changed}
}

// Top is the table.
func (a *Arcade) Top() []protocol.HighScore {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.table.Top()
}

// Start is p stepping up to the cabinet: back to game resume if it's theirs and waiting for them,
// else a new game. It says which.
func (a *Arcade) Start(p Player, resume any) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	keys := []string{p.Owner}
	if p.Connection != "" {
		keys = append(keys, "connection:"+p.Connection)
	}
	a.seq++
	if id, ok := resume.(string); ok {
		if was := a.games[id]; was != nil && was.Owner == p.Owner && !was.playing {
			was.playing, was.keys, was.seq = true, keys, a.seq
			return was.id
		}
	}
	a.prune()
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	counts := a.starts.left(keys) >= 1
	if counts {
		a.starts.take(keys, 1)
	}
	a.games[id] = &game{Player: p, id: id, keys: keys, level: 1, playing: true, counts: counts, seq: a.seq}
	return id
}

// Counts is whether game id can go on the table.
func (a *Arcade) Counts(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	g := a.games[id]
	return g != nil && g.counts
}

// Frame is a frame from the player of game id, on floor. A game's last frame puts its score up
// for the table.
func (a *Arcade) Frame(id string, f protocol.CabinetFrame, floor string) Verdict {
	a.mu.Lock()
	defer a.mu.Unlock()
	g := a.games[id]
	if g == nil || !g.playing {
		return None
	}
	pieces, lines := f.Pieces-g.pieces, f.Lines-g.lines
	adds := pieces >= 0 && lines >= 0 && f.Score >= g.score && pieces <= a.pieces.left(g.keys) && f.Lines*10 <= f.Pieces*4 && f.Level == LevelFor(f.Lines)
	clears := math.Inf(-1)
	if adds {
		clears = g.clear + clearPointsFor(g.lines, lines, pieces)
	}
	if !adds || f.Score > DropPoints*(f.Pieces+1)+clears {
		delete(a.games, g.id)
		return Void
	}
	a.pieces.take(g.keys, pieces)
	g.score, g.lines, g.level, g.pieces, g.clear = f.Score, f.Lines, f.Level, f.Pieces, clears
	if f.State == "over" {
		a.offer(g, floor)
		delete(a.games, g.id)
	}
	return OK
}

// Leave is the player of game id stepping away from it on floor (or leaving the office): it waits
// for them, with its score so far up for the table.
func (a *Arcade) Leave(id, floor string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	g := a.games[id]
	if g == nil || !g.playing {
		return
	}
	g.playing = false
	a.offer(g, floor)
}

// Flush puts the scores waiting on the table now.
func (a *Arcade) Flush() {
	a.mu.Lock()
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
	if len(a.pending) == 0 {
		a.mu.Unlock()
		return
	}
	a.recordedAt = time.Now()
	var waiting []pending
	for _, id := range a.order {
		waiting = append(waiting, a.pending[id])
	}
	clear(a.pending)
	a.order = nil
	scores := make([]protocol.HighScore, len(waiting))
	for i, w := range waiting {
		scores[i] = w.score
	}
	changed, first := a.table.Record(scores...)
	a.mu.Unlock()
	if !changed {
		return
	}
	floor := ""
	if first != nil {
		for _, w := range waiting {
			if w.score.Game == first.Game {
				floor = w.floor
			}
		}
	}
	a.changed(first, floor)
}

func (a *Arcade) offer(g *game, floor string) {
	if !g.counts || g.score <= g.offered {
		return
	}
	g.offered = g.score
	if _, ok := a.pending[g.id]; !ok {
		a.order = append(a.order, g.id)
	}
	a.pending[g.id] = pending{protocol.HighScore{Game: g.id, Name: g.Name, Color: g.Color, Score: g.score, Lines: g.lines, Level: g.level}, floor}
	if a.timer != nil {
		return
	}
	a.timer = time.AfterFunc(max(0, time.Until(a.recordedAt.Add(RecordEvery))), a.Flush)
}

// prune makes room for a new game, by dropping the ones left waiting longest.
func (a *Arcade) prune() {
	if len(a.games) < gamesKept {
		return
	}
	waiting := make([]*game, 0, len(a.games))
	for _, g := range a.games {
		if !g.playing {
			waiting = append(waiting, g)
		}
	}
	slices.SortFunc(waiting, func(x, y *game) int { return x.seq - y.seq })
	for _, g := range waiting {
		if len(a.games) < gamesKept {
			return
		}
		delete(a.games, g.id)
	}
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
