package usage

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// What an Antigravity CLI (agy) worker spends, read off its conversations' transcripts. Its hooks
// name each conversation's transcript (transcriptPath: <appData>/brain/<conversation>/.system_generated/logs/transcript.jsonl,
// under ~/.gemini). Every model call is a PLANNER_RESPONSE line with its model and tokens:
//
//	{"step_index":3,"type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-…","input_tokens":2411,"cache_read_tokens":8680,"output_tokens":249,…}
//
// input_tokens leaves the cache reads out. agy doesn't say what a call costs, and the office has
// no price list for its models, so its usage is tokens with the cost unknown. A subagent's
// conversation has a transcript of its own, which its hooks name too.

// AgyCursor is how far one transcript has been read.
type AgyCursor struct {
	Offset int64 `json:"offset"`
	// Step is the last step counted: a transcript written afresh isn't counted twice.
	Step float64 `json:"step"`
}

// AgyTracker is what an agy worker's transcripts add up to.
type AgyTracker struct {
	Files map[string]*AgyCursor `json:"files"`
	Total Counts                `json:"total"`
	Model string                `json:"model,omitempty"`
}

// RestoreAgy is a tracker as it was saved, or a fresh one.
func RestoreAgy(raw []byte) *AgyTracker {
	t := &AgyTracker{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, t)
	}
	if t.Files == nil {
		t.Files = map[string]*AgyCursor{}
	}
	return t
}

// maxAgyFiles is how many transcripts one worker's tracker follows (its conversation and subagents).
const maxAgyFiles = 200

// AgyTranscript is file when it is a transcript agy keeps under home's .gemini, as its real path
// (transcript_full.jsonl's short twin, which has the same steps): "" for anything else, so a hook
// can't have the office read some other file.
func AgyTranscript(file, home string) string {
	if !filepath.IsAbs(file) || home == "" {
		return ""
	}
	switch filepath.Base(file) {
	case "transcript.jsonl":
	case "transcript_full.jsonl":
		file = filepath.Join(filepath.Dir(file), "transcript.jsonl")
	default:
		return ""
	}
	root, err := filepath.EvalSymlinks(filepath.Join(home, ".gemini"))
	if err != nil {
		return ""
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	// <app>/brain/<conversation>/.system_generated/logs/transcript.jsonl
	if len(parts) != 6 || parts[1] != "brain" || parts[3] != ".system_generated" || parts[4] != "logs" {
		return ""
	}
	return real
}

// Follow adds a transcript (an AgyTranscript path) for Scan to read.
func (t *AgyTracker) Follow(file string) {
	if file == "" || t.Files[file] != nil || len(t.Files) >= maxAgyFiles {
		return
	}
	t.Files[file] = &AgyCursor{}
}

// Scan reads what was added to every transcript since last time, and says whether the usage moved.
func (t *AgyTracker) Scan() bool {
	changed := false
	for file, cur := range t.Files {
		if t.scanFile(file, cur) {
			changed = true
		}
	}
	return changed
}

func (t *AgyTracker) scanFile(file string, cur *AgyCursor) bool {
	f, err := os.OpenFile(file, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	// Written afresh: read it from the start; the steps already counted stay counted.
	if st.Size() < cur.Offset {
		cur.Offset = 0
	}
	changed := false
	for cur.Offset < st.Size() {
		n := min(st.Size()-cur.Offset, tailBytes)
		buf := make([]byte, n)
		got, err := f.ReadAt(buf, cur.Offset)
		if err != nil && err != io.EOF {
			return changed
		}
		buf = buf[:got]
		end := bytes.LastIndexByte(buf, '\n')
		if end < 0 {
			// A line longer than a chunk can't be a model call's: pass over it.
			if int64(got) == tailBytes {
				cur.Offset += int64(got)
				continue
			}
			break // a line still being written
		}
		for line := range bytes.SplitSeq(buf[:end], []byte{'\n'}) {
			if t.apply(cur, line) {
				changed = true
			}
		}
		cur.Offset += int64(end + 1)
	}
	return changed
}

func (t *AgyTracker) apply(cur *AgyCursor, line []byte) bool {
	if !bytes.Contains(line, []byte(`"PLANNER_RESPONSE"`)) {
		return false
	}
	var l map[string]any
	if json.Unmarshal(line, &l) != nil || l["type"] != "PLANNER_RESPONSE" {
		return false
	}
	step, ok := count(l["step_index"])
	if !ok || step <= cur.Step {
		return false
	}
	var n [3]float64
	for i, k := range []string{"input_tokens", "output_tokens", "cache_read_tokens"} {
		if l[k] == nil {
			continue
		}
		if n[i], ok = count(l[k]); !ok {
			return false
		}
	}
	cur.Step = step
	if n == [3]float64{} {
		return false
	}
	t.Total = countsOf(Add(t.Total.usage(), protocol.Usage{Input: n[0], Output: n[1], CacheRead: n[2], Calls: 1}, 1))
	if m, _ := l["model"].(string); m != "" && len(m) <= 100 {
		t.Model = m
	}
	return true
}

// Usage is what the transcripts add up to: tokens, with the cost unknown.
func (t *AgyTracker) Usage() protocol.Usage {
	u := t.Total.usage()
	no := false
	u.CostKnown = &no
	if t.Model != "" {
		m := t.Model
		u.Model = &m
	}
	return u
}
