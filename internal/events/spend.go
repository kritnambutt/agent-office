package events

import (
	"bufio"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"slices"
)

// Tally is what was spent on one model (or, as a total, on all of them): the usage events of a
// log summed.
type Tally struct {
	Model      string  `json:"model,omitempty"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Cost       float64 `json:"cost"`
	Calls      float64 `json:"calls"`
	// CostUnknown: some of it ran on a model the office has no price for, so Cost is less than it was.
	CostUnknown bool `json:"costUnknown,omitempty"`
}

// Add sums b into t.
func (t *Tally) Add(b Tally) {
	t.Input += b.Input
	t.Output += b.Output
	t.CacheRead += b.CacheRead
	t.CacheWrite += b.CacheWrite
	t.Cost += b.Cost
	t.Calls += b.Calls
	t.CostUnknown = t.CostUnknown || b.CostUnknown
}

// Tokens is every token in t.
func (t Tally) Tokens() float64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

// spent is one usage event, kept small.
type spent struct {
	at    int64
	tally Tally
}

// spendLog is how far a worker's log has been read for its usage, and what was found.
type spendLog struct {
	offset int64
	items  []spent
}

// Spent is what worker spent from since until until (ms; 0 for no bound), per model, the most
// costly first. Its log is read once and then only what was written since.
func (s *Store) Spent(worker string, since, until int64) ([]Tally, error) {
	if !workerID.MatchString(worker) {
		return nil, os.ErrNotExist
	}
	s.spendMu.Lock()
	defer s.spendMu.Unlock()
	if s.spend == nil {
		s.spend = map[string]*spendLog{}
	}
	sl := s.spend[worker]
	if sl == nil {
		sl = &spendLog{}
		s.spend[worker] = sl
	}
	if err := sl.catchUp(s.file(worker)); err != nil {
		delete(s.spend, worker)
		return nil, err
	}
	byModel := map[string]*Tally{}
	for _, it := range sl.items {
		if (since > 0 && it.at < since) || (until > 0 && it.at >= until) {
			continue
		}
		t := byModel[it.tally.Model]
		if t == nil {
			t = &Tally{Model: it.tally.Model}
			byModel[it.tally.Model] = t
		}
		t.Add(it.tally)
	}
	out := make([]Tally, 0, len(byModel))
	for _, t := range byModel {
		out = append(out, *t)
	}
	slices.SortFunc(out, func(a, b Tally) int {
		if c := cmp.Compare(b.Cost, a.Cost); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Tokens(), a.Tokens()); c != 0 {
			return c
		}
		return cmp.Compare(a.Model, b.Model)
	})
	return out, nil
}

// catchUp reads the lines written to file since it last did, keeping the usage events; a line
// still being written is left for next time.
func (sl *spendLog) catchUp(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// Pruned and started again: read it from the start.
	if info.Size() < sl.offset {
		sl.offset, sl.items = 0, nil
	}
	if _, err := f.Seek(sl.offset, io.SeekStart); err != nil {
		return err
	}
	br := bufio.NewReaderSize(f, maxLine)
	for {
		line, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// Too long to be one of ours: pass over it.
			n := int64(len(line))
			for err == bufio.ErrBufferFull {
				line, err = br.ReadSlice('\n')
				n += int64(len(line))
			}
			if err != nil {
				return nil
			}
			sl.offset += n
			continue
		}
		if err != nil {
			// The end, or a last line not finished yet.
			return nil
		}
		sl.offset += int64(len(line))
		var e struct {
			At    int64  `json:"at"`
			Kind  Kind   `json:"kind"`
			Model string `json:"model"`
			Usage *struct {
				Input, Output, CacheRead, CacheWrite, Cost, Calls float64
				CostKnown                                         *bool
				Model                                             string
			} `json:"usage"`
		}
		if json.Unmarshal(line, &e) != nil || e.Kind != Usage || e.Usage == nil {
			continue
		}
		u := e.Usage
		model := u.Model
		if model == "" {
			model = e.Model
		}
		sl.items = append(sl.items, spent{at: e.At, tally: Tally{
			Model: model, Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
			Cost: u.Cost, Calls: u.Calls, CostUnknown: u.CostKnown != nil && !*u.CostKnown,
		}})
	}
}
