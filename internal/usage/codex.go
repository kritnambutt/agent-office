package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	tailBytes   = 4 * 1024 * 1024
	headerBytes = 1024 * 1024
)

// count is a whole number of tokens: a safe integer, 0 or more.
func count(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && f == math.Trunc(f) && f >= 0 && f <= 1<<53-1
}

// CodexTokenUsage is Codex's cumulative token counts as a usage: the provider's total kept, cache
// reads and reasoning split from their parent counters. Nil when they don't add up.
func CodexTokenUsage(value any) *protocol.Usage {
	v, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	cacheWrite := v["cache_write_input_tokens"]
	if cacheWrite == nil {
		cacheWrite = 0.0
	}
	var n [6]float64
	for i, x := range []any{v["input_tokens"], v["output_tokens"], v["cached_input_tokens"], v["reasoning_output_tokens"], v["total_tokens"], cacheWrite} {
		if n[i], ok = count(x); !ok {
			return nil
		}
	}
	in, out, cache, reasoning, total, cw := n[0], n[1], n[2], n[3], n[4], n[5]
	if cache > in || reasoning > out || in+out > 1<<53-1 {
		return nil
	}
	// Codex can emit synthetic context-window-only snapshots on error: their reported total is kept,
	// and the incomplete breakdown said, rather than taken for billed usage.
	no := false
	u := &protocol.Usage{Input: in - cache, Output: out - reasoning, Reasoning: &reasoning, CacheRead: cache, CacheWrite: cw, TotalTokens: &total,
		CostKnown: &no, CallsKnown: &no}
	if total != in+out {
		yes := true
		u.Incomplete = &yes
	}
	return u
}

var codexSession = regexp.MustCompile(`^[a-zA-Z0-9-]{1,160}$`)

// CodexReader reads a Codex session's token counts off its rollout: only the root rollout its hooks
// name, never other conversations. Memory and reading are bounded, and the cumulative counters let
// a read of the tail recover the totals. Rollouts aren't a stable API: a record it doesn't know
// gives nothing rather than made-up usage.
type CodexReader struct{ stamp string }

// Read is the session's usage now, or nil when there's nothing new (or nothing it can trust).
func (r *CodexReader) Read(file, sessionID, home string) *protocol.Usage {
	if !filepath.IsAbs(file) || !codexSession.MatchString(sessionID) {
		return nil
	}
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil
	}
	target, err := filepath.EvalSymlinks(file)
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return nil
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if !slices.Contains([]string{"sessions", "archived_sessions"}, parts[0]) || slices.Contains(parts, "..") {
		return nil
	}
	if !strings.HasSuffix(filepath.Base(target), "-"+sessionID+".jsonl") {
		return nil
	}
	f, err := os.OpenFile(target, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	stamp := fmt.Sprintf("%s:%s:%v:%d:%d", target, sessionID, inode(st), st.Size(), st.ModTime().UnixNano())
	if stamp == r.stamp {
		return nil
	}
	head := make([]byte, min(st.Size(), headerBytes))
	n, _ := io.ReadFull(f, head)
	nl := bytes.IndexByte(head[:n], '\n')
	if nl < 0 {
		return nil
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID any `json:"id"`
		} `json:"payload"`
	}
	if json.Unmarshal(head[:nl], &meta) != nil || meta.Type != "session_meta" || meta.Payload.ID != sessionID {
		return nil
	}
	start := max(0, st.Size()-tailBytes)
	tail := make([]byte, st.Size()-start)
	n, _ = f.ReadAt(tail, start)
	lines := strings.Split(string(tail[:n]), "\n")
	lines = lines[:len(lines)-1] // a last line still being written is read after the next append
	if start > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.Contains(lines[i], `"token_count"`) {
			continue
		}
		var row any
		if json.Unmarshal([]byte(lines[i]), &row) != nil {
			continue
		}
		if get(row, "type") != "event_msg" || get(row, "payload", "type") != "token_count" {
			continue
		}
		u := CodexTokenUsage(get(row, "payload", "info", "total_token_usage"))
		if u == nil {
			continue
		}
		r.stamp = stamp
		return u
	}
	return nil
}

// CodexHome is where Codex logs its sessions for a worker in cwd with env.
func CodexHome(cwd string, env func(string) string) string {
	home := env("CODEX_HOME")
	if home == "" {
		h := env("HOME")
		if h == "" {
			h, _ = os.UserHomeDir()
		}
		home = filepath.Join(h, ".codex")
	}
	if !filepath.IsAbs(home) {
		home = filepath.Join(cwd, home)
	}
	return filepath.Clean(home)
}
