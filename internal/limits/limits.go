// Package limits reads the Claude plan limits of the account the workers run on (the 5-hour
// session and the week) for the meter under the workers in the sidebar (src/server/limits.ts).
// Claude Code answers a `get_usage` control request on its stream-json protocol with the numbers
// its /usage screen shows. Asking starts no conversation and costs nothing, and Claude Code deals
// with the sign-in (keychain, token refresh) itself.
package limits

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	pollEvery = 2 * time.Minute
	// minGap: someone walking in, or clicking the meter, reads again, at most this often.
	minGap  = 20 * time.Second
	timeout = 30 * time.Second
	// noPlan: no plan limits to show (an API key, Bedrock, Vertex, signed out): look again much later.
	noPlan = 30 * time.Minute
	// After this many failed reads in a row (no network, a claude too old to answer), wait longer.
	failsBeforeBackoff = 3
	backoff            = 10 * time.Minute
	labelMax           = 24
)

// Reader keeps reading one Claude sign-in's plan limits.
type Reader struct {
	claude string
	env    []string
	// wanted says whether anyone is in the office to see the numbers; polls are skipped when not.
	wanted   func() bool
	onChange func(protocol.PlanLimits)

	mu         sync.Mutex
	limits     protocol.PlanLimits
	modelWeeks []protocol.PlanWindow
	timer      *time.Timer
	running    bool
	lastRead   time.Time
	fails      int
	closed     bool
}

// New starts reading with the claude binary at claude ("" when it isn't installed: nothing is ever
// shown), in env. wanted and onChange are called with nothing locked.
func New(claude string, env []string, wanted func() bool, onChange func(protocol.PlanLimits)) *Reader {
	r := &Reader{claude: claude, env: env, wanted: wanted, onChange: onChange, limits: protocol.PlanLimits{Windows: []protocol.PlanWindow{}}}
	r.mu.Lock()
	r.schedule(0)
	r.mu.Unlock()
	return r
}

// State is the limits as last read.
func (r *Reader) State() protocol.PlanLimits {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.limits
}

// Refresh reads now, unless a read is running or one just finished.
func (r *Reader) Refresh() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running || time.Since(r.lastRead) < minGap {
		return
	}
	r.schedule(0)
}

// Close stops reading.
func (r *Reader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
	}
}

// schedule reads after d; r.mu is held.
func (r *Reader) schedule(d time.Duration) {
	if r.closed || r.claude == "" {
		return
	}
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(d, r.read)
}

func (r *Reader) read() {
	if !r.wanted() {
		r.mu.Lock()
		r.schedule(pollEvery)
		r.mu.Unlock()
		return
	}
	r.mu.Lock()
	r.running = true
	r.mu.Unlock()
	answer, ok := ask(r.claude, r.env)
	r.mu.Lock()
	r.running, r.lastRead = false, time.Now()
	if r.closed {
		r.mu.Unlock()
		return
	}
	next := pollEvery
	var told *protocol.PlanLimits
	if !ok {
		if r.fails++; r.fails >= failsBeforeBackoff {
			r.fails, next = 0, backoff
		}
	} else {
		r.fails = 0
		r.limits = r.parse(answer)
		if len(r.limits.Windows) == 0 {
			next = noPlan
		}
		l := r.limits
		told = &l
	}
	r.schedule(next)
	r.mu.Unlock()
	if told != nil {
		r.onChange(*told)
	}
}

// parse is Claude Code's answer as the meter shows it; r.mu is held.
func (r *Reader) parse(answer map[string]any) protocol.PlanLimits {
	out := protocol.PlanLimits{Windows: []protocol.PlanWindow{}, At: float64(time.Now().UnixMilli())}
	if plan, ok := answer["subscription_type"].(string); ok {
		plan = cut(plan, labelMax)
		out.Plan = &plan
	}
	rl, isObj := answer["rate_limits"].(map[string]any)
	if answer["rate_limits_available"] == false || !isObj {
		r.modelWeeks = nil
		return out
	}
	for _, w := range []*protocol.PlanWindow{toWindow("5h session", rl["five_hour"]), toWindow("Week", rl["seven_day"])} {
		if w != nil {
			out.Windows = append(out.Windows, *w)
		}
	}
	if scoped, ok := rl["model_scoped"].([]any); ok {
		r.modelWeeks = nil
		for _, m := range scoped {
			mm, _ := m.(map[string]any)
			name, _ := mm["display_name"].(string)
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			if w := toWindow(cut(name, labelMax)+" week", mm); w != nil {
				r.modelWeeks = append(r.modelWeeks, *w)
			}
		}
	} else if rl["seven_day_opus"] != nil || rl["seven_day_sonnet"] != nil {
		// Claude Code before per-model buckets.
		r.modelWeeks = nil
		for _, w := range []*protocol.PlanWindow{toWindow("Opus week", rl["seven_day_opus"]), toWindow("Sonnet week", rl["seven_day_sonnet"])} {
			if w != nil {
				r.modelWeeks = append(r.modelWeeks, *w)
			}
		}
	}
	out.Windows = append(out.Windows, r.modelWeeks...)
	return out
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func toWindow(label string, v any) *protocol.PlanWindow {
	w, _ := v.(map[string]any)
	u, ok := w["utilization"].(float64)
	if !ok || math.IsNaN(u) || math.IsInf(u, 0) {
		return nil
	}
	out := &protocol.PlanWindow{Label: label, Pct: math.Max(0, math.Min(100, u))}
	if s, ok := w["resets_at"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			ms := float64(t.UnixMilli())
			out.ResetsAt = &ms
		}
	}
	return out
}

// ask is Claude Code's structured /usage answer, or false when it couldn't give one.
func ask(claude string, env []string) (map[string]any, bool) {
	cmd := exec.Command(claude, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--tools", "",
		// Not the user's or the project's settings: no hooks, no MCP servers, no plugins, no transcript.
		"--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence")
	cmd.Dir, cmd.Env = os.TempDir(), env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, false
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	// No prompt is sent, so a closed stdin ends the session; a stuck one is killed.
	defer func() {
		stdin.Close()
		go func() {
			t := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
			_ = cmd.Wait()
			t.Stop()
		}()
	}()
	_, _ = stdin.Write([]byte(`{"type":"control_request","request_id":"usage","request":{"subtype":"get_usage","skip_behaviors":true}}` + "\n"))
	type result struct {
		answer map[string]any
		ok     bool
	}
	got := make(chan result, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
		for sc.Scan() {
			var msg struct {
				Type     string `json:"type"`
				Response struct {
					RequestID string         `json:"request_id"`
					Subtype   string         `json:"subtype"`
					Response  map[string]any `json:"response"`
				} `json:"response"`
			}
			if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.Type != "control_response" || msg.Response.RequestID != "usage" {
				continue
			}
			got <- result{msg.Response.Response, msg.Response.Subtype == "success" && msg.Response.Response != nil}
			return
		}
		got <- result{}
	}()
	select {
	case r := <-got:
		return r.answer, r.ok
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return nil, false
	}
}
