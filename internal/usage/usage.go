// Package usage is where a worker's numbers come from (src/server/usage.ts and
// src/server/codex-usage.ts).
//
// Claude Code hooks carry no usage, but every hook payload names the session's transcript
// (~/.claude/projects/<dir>/<session>.jsonl). Each assistant message in it records the API's usage
// (input, output, cache write, cache read) and the model, so tokens are exact and the cost is priced
// here from prices. Subagents (the Agent tool) log to <session>/subagents/*.jsonl next to it; those
// are read too. When a session ends, Claude Code appends a `cost-state` line with its own tally,
// which also covers calls that never reach the transcript (titles, summaries), and the worker's
// figures snap to it; anything logged after (a resume) is estimated on top again.
//
// The transcript format is Claude Code's own and may change: everything here is defensive, and a
// line it doesn't understand is skipped, never fatal.
package usage

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// Add is a + sign·b, over the counts every usage has.
func Add(a, b protocol.Usage, sign float64) protocol.Usage {
	return protocol.Usage{Input: a.Input + sign*b.Input, Output: a.Output + sign*b.Output, CacheWrite: a.CacheWrite + sign*b.CacheWrite,
		CacheRead: a.CacheRead + sign*b.CacheRead, Cost: a.Cost + sign*b.Cost, Calls: a.Calls + sign*b.Calls}
}

// IsZero says whether a usage counts nothing.
func IsZero(u protocol.Usage) bool {
	return u.Input == 0 && u.Output == 0 && u.CacheWrite == 0 && u.CacheRead == 0 && u.Cost == 0 && u.Calls == 0
}

// prices are USD per million tokens, [input, output, cache read], from the Claude pricing page. A
// 5-minute cache write costs 1.25x input, a 1-hour write 2x. First match wins, so newer generations
// come before the family they belong to. A model not listed gets Opus rates: a budget warning that
// comes early beats one that comes late.
var prices = []struct {
	re    *regexp.Regexp
	price [3]float64
}{
	{regexp.MustCompile(`fable-5-1|mythos-5-1`), [3]float64{10, 50, 0.25}},
	{regexp.MustCompile(`fable|mythos`), [3]float64{10, 50, 1}},
	{regexp.MustCompile(`opus-5-5`), [3]float64{4, 20, 0.2}},
	{regexp.MustCompile(`opus-(5|4-[5-8])`), [3]float64{5, 25, 0.5}},
	{regexp.MustCompile(`opus`), [3]float64{15, 75, 1.5}},
	{regexp.MustCompile(`sonnet-5`), [3]float64{2, 10, 0.2}},
	{regexp.MustCompile(`sonnet`), [3]float64{3, 15, 0.3}},
	{regexp.MustCompile(`haiku-4`), [3]float64{1, 5, 0.1}},
	{regexp.MustCompile(`haiku-3-5`), [3]float64{0.8, 4, 0.08}},
	{regexp.MustCompile(`haiku`), [3]float64{0.25, 1.25, 0.03}},
}

var opus = [3]float64{5, 25, 0.5}

const webSearchUSD = 0.01

// PriceOf is a model's price per million tokens: input, output and cache read.
func PriceOf(model string) [3]float64 {
	m := strings.ToLower(model)
	for _, p := range prices {
		if p.re.MatchString(m) {
			return p.price
		}
	}
	return opus
}

// num is a count: a finite number above 0, else 0.
func num(v any) float64 {
	f, ok := v.(float64)
	if !ok || math.IsInf(f, 0) || math.IsNaN(f) || f <= 0 {
		return 0
	}
	return f
}

func get(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// OfMessage is one assistant message's tokens, priced.
func OfMessage(model string, u any) protocol.Usage {
	input := num(get(u, "input_tokens"))
	output := num(get(u, "output_tokens"))
	cacheWrite := num(get(u, "cache_creation_input_tokens"))
	hour := math.Min(cacheWrite, num(get(u, "cache_creation", "ephemeral_1h_input_tokens")))
	cacheRead := num(get(u, "cache_read_input_tokens"))
	p := PriceOf(model)
	pin, pout, pread := p[0], p[1], p[2]
	cost := (input*pin+output*pout+(cacheWrite-hour)*pin*1.25+hour*pin*2+cacheRead*pread)/1e6 + num(get(u, "server_tool_use", "web_search_requests"))*webSearchUSD
	return protocol.Usage{Input: input, Output: output, CacheWrite: cacheWrite, CacheRead: cacheRead, Cost: cost, Calls: 1}
}

// --- Per-worker tracking -----------------------------------------------------------------------

// Counts is a usage's counts alone, as a tracker saves them.
type Counts struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheWrite float64 `json:"cacheWrite"`
	CacheRead  float64 `json:"cacheRead"`
	Cost       float64 `json:"cost"`
	Calls      float64 `json:"calls"`
}

func countsOf(u protocol.Usage) Counts {
	return Counts{u.Input, u.Output, u.CacheWrite, u.CacheRead, u.Cost, u.Calls}
}

func (c Counts) usage() protocol.Usage {
	return protocol.Usage{Input: c.Input, Output: c.Output, CacheWrite: c.CacheWrite, CacheRead: c.CacheRead, Cost: c.Cost, Calls: c.Calls}
}

// Cursor is how far a transcript has been read.
type Cursor struct {
	// Offset is the bytes of the file already read, always at a line boundary.
	Offset float64 `json:"offset"`
	// A message with several content blocks is logged once per block, with the same id and usage.
	LastID    string  `json:"lastId,omitempty"`
	LastUsage *Counts `json:"lastUsage,omitempty"`
}

// Base is Claude Code's own tally from the end of a session; At is the transcript time it covers up to.
type Base struct {
	Counts
	At float64 `json:"at"`
}

// Tracker is what a worker's session has used, as read so far; saved with the worker.
type Tracker struct {
	Files map[string]*Cursor `json:"files"`
	// Since is estimated from the messages logged after Base.
	Since Counts `json:"since"`
	// Transcript is the session's transcript, from the hook payloads.
	Transcript string `json:"transcript,omitempty"`
	Base       *Base  `json:"base,omitempty"`
	// At is the latest transcript timestamp seen.
	At float64 `json:"at,omitempty"`
	// Model is the one the session's own latest message ran on (not a subagent's).
	Model string `json:"model,omitempty"`
}

// NewTracker is a tracker that has read nothing.
func NewTracker() *Tracker { return &Tracker{Files: map[string]*Cursor{}} }

// Usage is the session's usage so far.
func (t *Tracker) Usage() protocol.Usage {
	u := t.Since.usage()
	if t.Base != nil {
		u = Add(t.Base.usage(), u, 1)
	}
	if t.Model != "" {
		m := t.Model
		u.Model = &m
	}
	return u
}

func asCounts(v any) *Counts {
	if _, ok := v.(map[string]any); !ok {
		return nil
	}
	return &Counts{num(get(v, "input")), num(get(v, "output")), num(get(v, "cacheWrite")), num(get(v, "cacheRead")), num(get(v, "cost")), num(get(v, "calls"))}
}

// Restore rebuilds a tracker saved by a previous run (decoded JSON); anything odd falls back to
// starting over.
func Restore(saved any) *Tracker {
	t := NewTracker()
	s, ok := saved.(map[string]any)
	if !ok {
		return t
	}
	if tr, ok := s["transcript"].(string); ok {
		t.Transcript = tr
	}
	if files, ok := s["files"].(map[string]any); ok {
		for file, c := range files {
			if _, ok := c.(map[string]any); !ok {
				continue
			}
			cur := &Cursor{Offset: num(get(c, "offset")), LastUsage: asCounts(get(c, "lastUsage"))}
			cur.LastID, _ = get(c, "lastId").(string)
			t.Files[file] = cur
		}
	}
	if base := asCounts(s["base"]); base != nil {
		t.Base = &Base{*base, num(get(s["base"], "at"))}
	}
	if since := asCounts(s["since"]); since != nil {
		t.Since = *since
	}
	if at := num(s["at"]); at != 0 {
		t.At = at
	}
	if m, ok := s["model"].(string); ok && modelID.MatchString(m) {
		t.Model = m
	}
	return t
}

// subagentFiles are the subagents' transcripts, in <transcript dir>/<session id>/subagents/.
func subagentFiles(transcript string) []string {
	dir := filepath.Join(filepath.Dir(transcript), strings.TrimSuffix(filepath.Base(transcript), ".jsonl"), "subagents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	for i, f := range out {
		out[i] = filepath.Join(dir, f)
	}
	return out
}

// Hook is a hook the session ran, as its transcript logs it.
type Hook struct {
	Text string
	Ok   bool
	// At is when (ms), when the line says.
	At *float64
}

// Scan reads whatever was appended to the session's transcripts. It says whether the totals
// changed, or a hook that ran in the session went to onHook (for the worker's feed).
func (t *Tracker) Scan(onHook func(Hook)) bool {
	if t.Transcript == "" {
		return false
	}
	changed := false
	for _, file := range append([]string{t.Transcript}, subagentFiles(t.Transcript)...) {
		cur := t.Files[file]
		if cur == nil {
			cur = &Cursor{}
			t.Files[file] = cur
		}
		for _, line := range readNewLines(file, cur) {
			var obj any
			if json.Unmarshal(line, &obj) != nil {
				continue
			}
			hook, isHook := HookFromTranscript(obj)
			if isHook && onHook != nil {
				onHook(hook)
			}
			if t.apply(cur, obj, file == t.Transcript) || (isHook && onHook != nil) {
				changed = true
			}
		}
	}
	return changed
}

// modelID is a model id as a session logs it: Claude Code's own placeholder messages ("<synthetic>")
// aren't one.
var modelID = regexp.MustCompile(`^[\w.:/@\[\]-]{1,120}$`)

// parseTime is Date.parse for a transcript's timestamps (ISO 8601): ms, or NaN.
func parseTime(v any) float64 {
	s, ok := v.(string)
	if !ok {
		return math.NaN()
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z07:00", "2006-01-02"} {
		if at, err := time.Parse(layout, s); err == nil {
			return float64(at.UnixMilli())
		}
	}
	return math.NaN()
}

// apply takes one transcript line; main when it's from the session's own transcript rather than a
// subagent's.
func (t *Tracker) apply(cur *Cursor, line any, main bool) bool {
	l, ok := line.(map[string]any)
	if !ok {
		return false
	}
	at := parseTime(l["timestamp"])
	if at > t.At {
		t.At = at
	}
	switch l["type"] {
	case "assistant":
		msg, ok := l["message"].(map[string]any)
		if !ok {
			return false
		}
		id, ok := msg["id"].(string)
		if !ok || !truthy(msg["usage"]) {
			return false
		}
		model, _ := msg["model"].(string)
		if main && !truthy(l["isSidechain"]) && modelID.MatchString(model) {
			t.Model = model
		}
		// Already inside Claude Code's own tally.
		if t.Base != nil && at <= t.Base.At {
			return false
		}
		u := OfMessage(model, msg["usage"])
		delta := u
		if cur.LastID == id && cur.LastUsage != nil {
			delta = Add(u, cur.LastUsage.usage(), -1)
		}
		cur.LastID = id
		c := countsOf(u)
		cur.LastUsage = &c
		if IsZero(delta) {
			return false
		}
		t.Since = countsOf(Add(t.Since.usage(), delta, 1))
		return true
	case "cost-state":
		total, isNum := l["totalCostUSD"].(float64)
		models, isObj := l["modelUsage"].(map[string]any)
		if !isNum || !isObj || truthy(l["hasUnknownModelCost"]) {
			return false
		}
		_ = total
		var base Counts
		// Object.values goes in the keys' order, which JSON.parse kept: added up, the order only
		// matters to the float sums of whole numbers, which it doesn't.
		for _, m := range models {
			if _, ok := m.(map[string]any); !ok {
				continue
			}
			base.Input += num(get(m, "inputTokens"))
			base.Output += num(get(m, "outputTokens"))
			base.CacheWrite += num(get(m, "cacheCreationInputTokens"))
			base.CacheRead += num(get(m, "cacheReadInputTokens"))
		}
		base.Cost = num(l["totalCostUSD"])
		base.Calls = t.Usage().Calls
		t.Base = &Base{base, t.At}
		t.Since = Counts{}
		return true
	}
	return false
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

const chunk = 4 * 1024 * 1024

// readNewLines is the complete lines appended since the cursor; a half-written last line waits for
// the next read.
func readNewLines(file string, cur *Cursor) [][]byte {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	size := st.Size()
	if size < int64(cur.Offset) {
		// Shorter than last time: not the file we knew. Start over.
		cur.Offset, cur.LastID, cur.LastUsage = 0, "", nil
	}
	var lines [][]byte
	want := int64(chunk)
	for int64(cur.Offset) < size {
		n := min(want, size-int64(cur.Offset))
		buf := make([]byte, n)
		got, _ := f.ReadAt(buf, int64(cur.Offset))
		if got <= 0 {
			return lines
		}
		end := bytes.LastIndexByte(buf[:got], '\n')
		if end < 0 {
			if int64(got) < size-int64(cur.Offset) {
				want *= 2 // one line longer than the chunk: read more of it
				continue
			}
			return lines // the tail is still being written
		}
		cur.Offset += float64(end + 1)
		want = chunk
		for _, line := range bytes.Split(buf[:end], []byte{'\n'}) {
			if len(line) > 0 {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

var (
	hookType = regexp.MustCompile(`^hook_(?:success|.*error.*|cancelled|stopped.*)$|^async_hook_response$`)
	upToBase = regexp.MustCompile(`^.*[/\\]`)
	plugin   = regexp.MustCompile(`@.*$`)
)

// HookFromTranscript is a hook the session ran, from a transcript line (one the office's own hooks
// ran isn't one).
func HookFromTranscript(line any) (Hook, bool) {
	l, _ := line.(map[string]any)
	if l["type"] != "attachment" {
		return Hook{}, false
	}
	a, ok := l["attachment"].(map[string]any)
	typ, isStr := a["type"].(string)
	name, named := a["hookName"].(string)
	if !ok || !isStr || !named || !hookType.MatchString(typ) {
		return Hook{}, false
	}
	command, _ := a["command"].(string)
	if strings.Contains(command, "AGENT_OFFICE_HOOK") {
		return Hook{}, false
	}
	exit := 0.0
	if c, ok := a["exitCode"]; ok && c != nil {
		exit, _ = c.(float64)
		if _, isNum := c.(float64); !isNum {
			exit = math.NaN()
		}
	}
	ok = typ == "hook_success" || (typ == "async_hook_response" && exit == 0)
	what := ""
	if command != "" && command != "command hook" {
		what = " · " + upToBase.ReplaceAllString(command, "")
	} else if p, isStr := a["pluginId"].(string); isStr {
		what = " · " + plugin.ReplaceAllString(p, "")
	}
	text := name + what
	if !ok {
		text += " ✗"
	}
	h := Hook{Text: text, Ok: ok}
	if at := parseTime(l["timestamp"]); !math.IsNaN(at) {
		h.At = &at
	}
	return h, true
}
