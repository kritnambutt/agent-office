package events

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTheLogIsAppendedInOrder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "events")
	s := Open(dir)
	for i, k := range []Kind{Hire, Prompt, ToolStart, ToolEnd, TurnEnd} {
		e, ok := s.Append(Event{Worker: "w-1", Kind: k, At: int64(1000 * (i + 1))})
		if !ok || e.Seq != int64(i+1) {
			t.Fatalf("event %d: seq %d ok %v", i, e.Seq, ok)
		}
	}
	if _, ok := s.Append(Event{Worker: "../escape", Kind: Hire}); ok {
		t.Fatal("wrote a log outside the folder")
	}
	if _, ok := s.Append(Event{Worker: "w-1"}); ok {
		t.Fatal("wrote an event with no kind")
	}
	if e, _ := s.Append(Event{Worker: "w-2", Kind: Hire}); e.Seq != 1 || e.At == 0 {
		t.Fatalf("another worker's first event: %+v", e)
	}

	all, err := s.Read("w-1", 0, 0, 0, 0)
	if err != nil || len(all.Events) != 5 || all.More || all.Skipped != 0 || all.Events[2].Kind != ToolStart {
		t.Fatalf("read %+v %v", all, err)
	}
	page, _ := s.Read("w-1", 1, 0, 0, 2)
	if len(page.Events) != 2 || page.Events[0].Seq != 2 || !page.More {
		t.Fatalf("page %+v", page)
	}
	between, _ := s.Read("w-1", 0, 2000, 4000, 0)
	if len(between.Events) != 2 || between.Events[0].Seq != 2 || between.Events[1].Seq != 3 {
		t.Fatalf("between %+v", between)
	}
	if _, err := s.Read("w-none", 0, 0, 0, 0); !os.IsNotExist(err) {
		t.Fatalf("no log: %v", err)
	}

	// The next office carries on the numbering.
	again := Open(dir)
	if e, _ := again.Append(Event{Worker: "w-1", Kind: Exit}); e.Seq != 6 {
		t.Fatalf("after reopening: seq %d", e.Seq)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "w-1.jsonl"))
	if info, _ := os.Stat(filepath.Join(dir, "w-1.jsonl")); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	var first map[string]any
	_ = json.Unmarshal(b[:bytesIndex(b, '\n')], &first)
	if first["seq"] != 1.0 || first["kind"] != "hire" || first["worker"] != "w-1" {
		t.Fatalf("first line %s", b)
	}
}

func bytesIndex(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return len(b)
}

// Lines that aren't events are passed over and counted; one cut short by a crash isn't glued to
// the next event.
func TestBadLinesAreSkippedAndCounted(t *testing.T) {
	dir := t.TempDir()
	good, _ := marshal(Event{Seq: 1, At: 1, Worker: "w-1", Kind: Hire})
	long := make([]byte, maxLine+10)
	for i := range long {
		long[i] = 'x'
	}
	content := string(good) + "\nnot json\n\n{\"seq\":0,\"kind\":\"hire\"}\n" + string(long) + "\n{\"seq\":7,\"kind\":\"pro"
	if err := os.WriteFile(filepath.Join(dir, "w-1.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	page, err := s.Read("w-1", 0, 0, 0, 0)
	if err != nil || len(page.Events) != 1 || page.Skipped != 4 {
		t.Fatalf("read %+v %v", page, err)
	}
	e, _ := s.Append(Event{Worker: "w-1", Kind: Prompt})
	if e.Seq != 2 {
		t.Fatalf("seq after the torn line: %d", e.Seq)
	}
	page, _ = s.Read("w-1", 0, 0, 0, 0)
	if len(page.Events) != 2 || page.Events[1].Kind != Prompt || page.Skipped != 4 {
		t.Fatalf("after appending %+v", page)
	}
}

// Many writers at once: every line whole, every seq once.
func TestWritersDontMix(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	var wg sync.WaitGroup
	for g := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				e := Event{Worker: "w-1", Kind: ToolStart, Tool: "Bash"}
				e.SetArgs(map[string]any{"command": string(make([]byte, 1500)), "g": g})
				if _, ok := s.Append(e); !ok {
					t.Error("not written")
				}
			}
		}()
	}
	wg.Wait()
	f, _ := os.Open(filepath.Join(dir, "w-1.jsonl"))
	defer f.Close()
	seen := map[int64]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, maxLine)
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("a mixed line: %v", err)
		}
		if seen[e.Seq] {
			t.Fatalf("seq %d twice", e.Seq)
		}
		seen[e.Seq] = true
	}
	if len(seen) != 1000 || !seen[1] || !seen[1000] {
		t.Fatalf("%d events", len(seen))
	}
}

func TestOldLogsAreLetGo(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"w-old.jsonl", "w-new.jsonl", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().AddDate(0, 0, -KeepDays-1)
	for _, name := range []string{"w-old.jsonl", "notes.txt"} {
		_ = os.Chtimes(filepath.Join(dir, name), old, old)
	}
	Open(dir)
	for name, want := range map[string]bool{"w-old.jsonl": false, "w-new.jsonl": true, "notes.txt": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s kept: %v", name, err == nil)
		}
	}
}

// A reader following a log is woken by the next event, and List finds every log, latest first.
func TestWaitingForTheNextEventAndListingLogs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "events")
	s := Open(dir)
	if got := s.List(); len(got) != 0 {
		t.Fatalf("no logs yet: %+v", got)
	}
	s.Append(Event{Worker: "w-1", Kind: Hire, Name: "Ada"})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if !s.Wait(ctx, "w-1", 0) {
		t.Fatal("an event already there didn't count")
	}
	if s.Wait(ctx, "w-1", 1) {
		t.Fatal("woke with nothing new")
	}
	woke := make(chan bool)
	go func() { woke <- s.Wait(context.Background(), "w-1", 1) }()
	time.Sleep(10 * time.Millisecond)
	s.Append(Event{Worker: "w-1", Kind: Prompt})
	select {
	case ok := <-woke:
		if !ok {
			t.Fatal("woke without an event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never woke")
	}
	if s.Wait(context.Background(), "../x", 0) {
		t.Fatal("waited on a bad id")
	}

	s.Append(Event{Worker: "w-2", Kind: Hire})
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "w-1.jsonl"), old, old)
	_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600)
	got := s.List()
	if len(got) != 2 || got[0].Worker != "w-2" || got[1].Worker != "w-1" || got[1].Bytes == 0 {
		t.Fatalf("list %+v", got)
	}
	if !s.Has("w-1") || s.Has("w-3") || s.Has("../w-1") {
		t.Fatal("Has")
	}
	first, _ := s.Read("w-1", 0, 0, 0, 1)
	if first.Events[0].Name != "Ada" || !first.More {
		t.Fatalf("hire %+v", first)
	}
}

// A log that grows past MaxBytes lets go of its oldest events, its hire kept, and carries on.
func TestALongLogIsTrimmed(t *testing.T) {
	was, kept := MaxBytes, KeepBytes
	MaxBytes, KeepBytes = 4000, 2000
	t.Cleanup(func() { MaxBytes, KeepBytes = was, kept })
	dir := filepath.Join(t.TempDir(), "events")
	s := Open(dir)
	s.Append(Event{Worker: "w-1", Kind: Hire, Name: "Ada"})
	for range 100 {
		e := Event{Worker: "w-1", Kind: ToolStart, Tool: "Bash"}
		e.SetText(strings.Repeat("x", 50))
		s.Append(e)
	}
	info, _ := os.Stat(filepath.Join(dir, "w-1.jsonl"))
	if info.Size() > MaxBytes {
		t.Fatalf("log is %d bytes", info.Size())
	}
	all, _ := s.Read("w-1", 0, 0, 0, 0)
	if all.Skipped != 0 || all.Events[0].Kind != Hire || all.Events[0].Name != "Ada" || all.Events[1].Seq < 50 || all.Events[len(all.Events)-1].Seq != 101 {
		t.Fatalf("after trimming: %d events, first %+v, second seq %d", len(all.Events), all.Events[0], all.Events[1].Seq)
	}
	// Numbering carries on, here and in the next office.
	if e, _ := s.Append(Event{Worker: "w-1", Kind: TurnEnd}); e.Seq != 102 {
		t.Fatalf("next seq %d", e.Seq)
	}
	if e, _ := Open(dir).Append(Event{Worker: "w-1", Kind: TurnEnd}); e.Seq != 103 {
		t.Fatalf("reopened seq %d", e.Seq)
	}
	if _, err := os.Stat(filepath.Join(dir, "w-1.jsonl.trim")); !os.IsNotExist(err) {
		t.Fatal("left its temp file")
	}
}

func TestTailIsTheLastEvents(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "events"))
	for i := 0; i < 7; i++ {
		s.Append(Event{Worker: "w-1", Kind: Prompt, At: int64(i + 1)})
	}
	got := s.Tail("w-1", 3)
	if len(got) != 3 || got[0].Seq != 5 || got[2].Seq != 7 {
		t.Fatalf("tail %+v", got)
	}
	if all := s.Tail("w-1", 50); len(all) != 7 || all[0].Seq != 1 {
		t.Fatalf("tail of a short log %+v", all)
	}
	if s.Tail("w-none", 3) != nil || s.Tail("../x", 3) != nil {
		t.Fatal("a log that isn't there")
	}
}
