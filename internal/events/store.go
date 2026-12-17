package events

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// KeepDays is how long a worker's log is kept after its last event.
const KeepDays = 90

// MaxBytes is the most a worker's log grows to: past it, its oldest events are let go (its hire
// is kept), down to KeepBytes, so a worker that works for months keeps a log that's quick to read.
var (
	MaxBytes  int64 = 16 << 20
	KeepBytes int64 = 8 << 20
)

// maxLine is the longest line the reader takes as an event; ours are a few KB at most.
const maxLine = 64 * 1024

// workerID is what a log's file can be named after.
var workerID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_\-]{0,99}$`)

// Store is a floor's event logs, in dir: one file per worker, appended to and never rewritten.
type Store struct {
	dir string
	now func() time.Time

	mu     sync.Mutex
	logs   map[string]*log
	pruned time.Time

	// spend is each worker's usage events, read off its log as far as it has been (Spent).
	spendMu sync.Mutex
	spend   map[string]*spendLog
}

// log is one worker's file and the seq its next event gets.
type log struct {
	mu   sync.Mutex
	next int64
	// torn: the file ends in a line cut short (the office stopped mid-write), which the next
	// event mustn't be glued to.
	torn bool
	// wake is closed (and made anew) when an event is written, for those waiting on one.
	wake chan struct{}
}

// Open opens the logs in dir (made when the first event comes), and lets go of those whose
// worker did nothing for KeepDays.
func Open(dir string) *Store {
	s := &Store{dir: dir, now: time.Now, logs: map[string]*log{}}
	s.Prune()
	return s
}

func (s *Store) file(worker string) string { return filepath.Join(s.dir, worker+".jsonl") }

// Prune deletes the logs nothing was written to for KeepDays.
func (s *Store) Prune() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.pruned = s.now()
	s.mu.Unlock()
	cutoff := s.now().AddDate(0, 0, -KeepDays)
	for _, d := range entries {
		name := d.Name()
		if d.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cutoff) {
			s.mu.Lock()
			delete(s.logs, strings.TrimSuffix(name, ".jsonl"))
			s.mu.Unlock()
			_ = os.Remove(filepath.Join(s.dir, name))
		}
	}
}

func (s *Store) log(worker string) *log {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.logs[worker]
	if l == nil {
		l = &log{next: lastSeq(s.file(worker)) + 1, torn: torn(s.file(worker)), wake: make(chan struct{})}
		s.logs[worker] = l
	}
	return l
}

// Append writes e at the end of its worker's log, numbered after the last one and stamped now
// unless it has a time, and says what was written. A log that can't be written to doesn't stop
// the office: the event is dropped (ok is false).
func (s *Store) Append(e Event) (Event, bool) {
	if !workerID.MatchString(e.Worker) || e.Kind == "" {
		return e, false
	}
	if e.At == 0 {
		e.At = s.now().UnixMilli()
	}
	// An office left running lets go of old logs once a day too.
	s.mu.Lock()
	stale := s.now().Sub(s.pruned) > 24*time.Hour
	if stale {
		s.pruned = s.now()
	}
	s.mu.Unlock()
	if stale {
		go s.Prune()
	}
	l := s.log(e.Worker)
	l.mu.Lock()
	defer l.mu.Unlock()
	e.Seq = l.next
	line, err := marshal(e)
	if err != nil {
		return e, false
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return e, false
	}
	f, err := os.OpenFile(s.file(e.Worker), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return e, false
	}
	if l.torn {
		line = append([]byte{'\n'}, line...)
	}
	// One write a line, so lines from two writers never mix.
	_, err = f.Write(append(line, '\n'))
	var size int64
	if info, serr := f.Stat(); serr == nil {
		size = info.Size()
	}
	_ = f.Close()
	if err != nil {
		return e, false
	}
	if size > MaxBytes {
		trim(s.file(e.Worker), KeepBytes)
	}
	l.next++
	l.torn = false
	close(l.wake)
	l.wake = make(chan struct{})
	return e, true
}

// trim lets go of the oldest events of file but its first (the hire), keeping the last keep bytes
// of whole lines. The file is written anew beside it and put in its place, so a reader that has it
// open still reads the old one whole.
func trim(file string, keep int64) {
	b, err := os.ReadFile(file)
	if err != nil || int64(len(b)) <= keep {
		return
	}
	first := bytes.IndexByte(b, '\n') + 1
	from := int64(len(b)) - keep
	if from < int64(first) {
		return
	}
	// From the start of a line.
	nl := bytes.IndexByte(b[from:], '\n')
	if nl < 0 {
		return
	}
	from += int64(nl) + 1
	tmp := file + ".trim"
	out := append(append([]byte{}, b[:first]...), b[from:]...)
	if os.WriteFile(tmp, out, 0o600) != nil {
		_ = os.Remove(tmp)
		return
	}
	if os.Rename(tmp, file) != nil {
		_ = os.Remove(tmp)
	}
}

// Wait waits until worker's log has an event after seq after, or ctx is done, and says which.
func (s *Store) Wait(ctx context.Context, worker string, after int64) bool {
	if !workerID.MatchString(worker) {
		return false
	}
	l := s.log(worker)
	l.mu.Lock()
	have, wake := l.next-1 > after, l.wake
	l.mu.Unlock()
	if have {
		return true
	}
	select {
	case <-wake:
		return true
	case <-ctx.Done():
		return false
	}
}

// Log is one worker's log, as List finds it.
type Log struct {
	Worker string `json:"worker"`
	// Bytes is how big the file is, Last when it was last written to (ms).
	Bytes int64 `json:"bytes"`
	Last  int64 `json:"last"`
}

// List is every worker's log in the store, the one written to last first.
func (s *Store) List() []Log {
	out := []Log{}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return out
	}
	for _, d := range entries {
		name := d.Name()
		worker := strings.TrimSuffix(name, ".jsonl")
		if d.IsDir() || worker == name || !workerID.MatchString(worker) {
			continue
		}
		if info, err := d.Info(); err == nil {
			out = append(out, Log{Worker: worker, Bytes: info.Size(), Last: info.ModTime().UnixMilli()})
		}
	}
	slices.SortStableFunc(out, func(a, b Log) int { return cmp.Compare(b.Last, a.Last) })
	return out
}

// Has says whether worker has a log in the store.
func (s *Store) Has(worker string) bool {
	if !workerID.MatchString(worker) {
		return false
	}
	_, err := os.Stat(s.file(worker))
	return err == nil
}

// Page is a stretch of a worker's log.
type Page struct {
	Events []Event `json:"events"`
	// Skipped counts lines that weren't an event (cut short, or not JSON), passed over.
	Skipped int `json:"skipped"`
	// More: there are events after these.
	More bool `json:"more"`
}

// Read is up to limit events of worker's log after seq after (0 for the start), and only those
// at or after since and before until when they're set (ms; 0 for no bound).
func (s *Store) Read(worker string, after int64, since, until int64, limit int) (Page, error) {
	page := Page{Events: []Event{}}
	if !workerID.MatchString(worker) {
		return page, os.ErrNotExist
	}
	f, err := os.Open(s.file(worker))
	if err != nil {
		return page, err
	}
	defer f.Close()
	err = scan(f, func(e Event, ok bool) bool {
		if !ok {
			page.Skipped++
			return true
		}
		if e.Seq <= after || (since > 0 && e.At < since) || (until > 0 && e.At >= until) {
			return true
		}
		if limit > 0 && len(page.Events) == limit {
			page.More = true
			return false
		}
		page.Events = append(page.Events, e)
		return true
	})
	return page, err
}

// Tail is the last n events of worker's log, oldest first, kept as the file is read so a long
// log isn't held whole.
func (s *Store) Tail(worker string, n int) []Event {
	if !workerID.MatchString(worker) || n <= 0 {
		return nil
	}
	f, err := os.Open(s.file(worker))
	if err != nil {
		return nil
	}
	defer f.Close()
	ring := make([]Event, 0, n)
	start := 0
	_ = scan(f, func(e Event, ok bool) bool {
		if !ok {
			return true
		}
		if len(ring) < n {
			ring = append(ring, e)
		} else {
			ring[start] = e
			start = (start + 1) % n
		}
		return true
	})
	return append(ring[start:], ring[:start]...)
}

// scan hands each line of r to f, as an event or not (ok false), until f says stop.
func scan(r io.Reader, f func(e Event, ok bool) bool) error {
	br := bufio.NewReaderSize(r, maxLine)
	for {
		line, err := br.ReadSlice('\n')
		long := errors.Is(err, bufio.ErrBufferFull)
		if long {
			// Too long to be one of ours: pass over the rest of it.
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
		}
		if len(bytes.TrimSpace(line)) > 0 || long {
			// A last line with no newline is one still being written, or cut short: not an event.
			complete := !long && len(line) > 0 && line[len(line)-1] == '\n'
			var e Event
			ok := complete && json.Unmarshal(line, &e) == nil && e.Seq > 0 && e.Kind != ""
			if !f(e, ok) {
				return nil
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
}

// lastSeq is the highest seq in file, 0 for none.
func lastSeq(file string) int64 {
	f, err := os.Open(file)
	if err != nil {
		return 0
	}
	defer f.Close()
	var last int64
	_ = scan(f, func(e Event, ok bool) bool {
		if ok && e.Seq > last {
			last = e.Seq
		}
		return true
	})
	return last
}

// torn: file doesn't end where a line does.
func torn(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return false
	}
	b := make([]byte, 1)
	_, err = f.ReadAt(b, info.Size()-1)
	return err == nil && b[0] != '\n'
}

// LastWrite is when worker's log was last written to; zero when it has none.
func (s *Store) LastWrite(worker string) time.Time {
	if !workerID.MatchString(worker) {
		return time.Time{}
	}
	info, err := os.Stat(s.file(worker))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
