// Package savings keeps what the office's token savers spared the workers' context: squeeze (a
// command's output cut down by its filter) and the code tools (an outline or one function where the
// agent would have read the whole file). Each saving is a line in a floor's savings.jsonl, written
// by whoever made it: `agent-office squeeze`, run in a worker's shell, and the office's /office/code.
// Sum adds them up per saver, per worker and per command, and Slipped reads a worker's event log for
// the shell commands that went into its context uncut, so a filter can be written for them.
//
// Bytes are what's measured; tokens are bytes over BytesPerToken, an estimate.
package savings

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// File is the savings log's name in a floor's .agent-office folder.
	File = "savings.jsonl"
	// BytesPerToken is how many bytes of output are taken to be one token.
	BytesPerToken = 4
	// MaxBytes is how big the log grows before its older half is dropped.
	MaxBytes = 2 << 20
	// Top is how many workers, commands and slipped commands a report lists.
	Top = 12
)

// The savers.
const (
	Squeeze = "squeeze"
	Code    = "office-code"
)

// Entry is one saving: By ran What for Worker, which would have put Raw bytes in its context and
// put Kept.
type Entry struct {
	At     int64  `json:"at"`
	Worker string `json:"worker,omitempty"`
	By     string `json:"by"`
	What   string `json:"what"`
	Raw    int    `json:"raw"`
	Kept   int    `json:"kept"`
}

// Tokens is about how many tokens n bytes are.
func Tokens(n int) float64 { return float64(max(n, 0)) / BytesPerToken }

// Append adds e to the log at path, made if it isn't there; at is now when e has none. A log past
// MaxBytes keeps its newer half. It's one write of one line, so savers in several processes can share
// a log.
func Append(path string, e Entry) error {
	if e.At == 0 {
		e.At = time.Now().UnixMilli()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	info, _ := f.Stat()
	f.Close()
	if err == nil && info != nil && info.Size() > MaxBytes {
		trim(path)
	}
	return err
}

// trim keeps the newer half of the log.
func trim(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	half := b[len(b)/2:]
	if i := bytes.IndexByte(half, '\n'); i >= 0 {
		half = half[i+1:]
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, half, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

// Read is the log's entries at or after since and before until (ms; 0 for no bound). A log that
// isn't there has none; a line that isn't an entry is passed over.
func Read(path string, since, until int64) []Entry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.By == "" {
			continue
		}
		if (since > 0 && e.At < since) || (until > 0 && e.At >= until) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Line is what one saver, worker or command came to.
type Line struct {
	Key string `json:"key"`
	// Name is a worker's name, on its line, when the office knows it.
	Name string `json:"name,omitempty"`
	// By is the saver, on a command's line.
	By   string `json:"by,omitempty"`
	Runs int    `json:"runs"`
	Raw  int    `json:"raw"`
	Kept int    `json:"kept"`
	// Saved is the tokens spared, about.
	Saved float64 `json:"saved"`
}

func (l *Line) add(e Entry) {
	l.Runs++
	l.Raw += e.Raw
	l.Kept += e.Kept
	l.Saved += Tokens(e.Raw - e.Kept)
}

// Report is the savings over a stretch.
type Report struct {
	Runs  int     `json:"runs"`
	Raw   int     `json:"raw"`
	Kept  int     `json:"kept"`
	Saved float64 `json:"saved"`
	// By is each saver's line; Workers each worker's (Key its id) and Commands each command's (a
	// command's first words, or a code tool's name), the most saved first.
	By       []Line `json:"by"`
	Workers  []Line `json:"workers"`
	Commands []Line `json:"commands"`
	// Slipped are the shell commands that went into a context uncut, the most output first.
	Slipped []Slip `json:"slipped"`
}

// Sum adds entries up.
func Sum(entries []Entry) Report {
	r := Report{By: []Line{}, Workers: []Line{}, Commands: []Line{}, Slipped: []Slip{}}
	by, workers, commands := map[string]*Line{}, map[string]*Line{}, map[string]*Line{}
	get := func(m map[string]*Line, key, saver string) *Line {
		if m[key] == nil {
			m[key] = &Line{Key: key, By: saver}
		}
		return m[key]
	}
	for _, e := range entries {
		r.Runs++
		r.Raw += e.Raw
		r.Kept += e.Kept
		r.Saved += Tokens(e.Raw - e.Kept)
		get(by, e.By, "").add(e)
		if e.Worker != "" {
			get(workers, e.Worker, "").add(e)
		}
		get(commands, e.By+"\x00"+e.What, e.By).add(e)
	}
	for _, l := range commands {
		l.Key = l.Key[len(l.By)+1:]
	}
	r.By, r.Workers, r.Commands = sorted(by, 0), sorted(workers, Top), sorted(commands, Top)
	return r
}

func sorted(m map[string]*Line, top int) []Line {
	out := make([]Line, 0, len(m))
	for _, l := range m {
		out = append(out, *l)
	}
	slices.SortFunc(out, func(a, b Line) int {
		return cmp.Or(cmp.Compare(b.Saved, a.Saved), cmp.Compare(b.Runs, a.Runs), strings.Compare(a.By, b.By), strings.Compare(a.Key, b.Key))
	})
	if top > 0 && len(out) > top {
		out = out[:top]
	}
	return out
}

// Merge is r with o's savings added, as Sum of both their entries would be but for the lists, which
// are joined line by line.
func (r Report) Merge(o Report) Report {
	r.Runs += o.Runs
	r.Raw += o.Raw
	r.Kept += o.Kept
	r.Saved += o.Saved
	join := func(a, b []Line, top int) []Line {
		m := map[string]*Line{}
		for _, l := range append(slices.Clone(a), b...) {
			k := l.By + "\x00" + l.Key
			if m[k] == nil {
				c := l
				m[k] = &c
				continue
			}
			m[k].Runs += l.Runs
			m[k].Raw += l.Raw
			m[k].Kept += l.Kept
			m[k].Saved += l.Saved
		}
		return sorted(m, top)
	}
	r.By, r.Workers, r.Commands = join(r.By, o.By, 0), join(r.Workers, o.Workers, Top), join(r.Commands, o.Commands, Top)
	r.Slipped = JoinSlips(r.Slipped, o.Slipped)
	return r
}
