package pty

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// testdata/screens.json holds what xterm.js shows for each case (scripts/gen-go-pty.ts).

type check struct {
	Cursor     [2]int           `json:"cursor"`
	Alt        bool             `json:"alt"`
	Title      string           `json:"title"`
	Rows       map[string][]any `json:"rows"`
	Scrollback struct {
		Lines  int    `json:"lines"`
		Sha256 string `json:"sha256"`
	} `json:"scrollback"`
}

type step struct {
	Feed   int     `json:"feed"`
	Write  *string `json:"write"`
	Resize *[2]int `json:"resize"`
	Check  *check  `json:"check"`
}

type screenCase struct {
	Name  string `json:"name"`
	Trace string `json:"trace"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
	Steps []step `json:"steps"`
}

func readChunks(t *testing.T, file string) [][]byte {
	f, err := os.Open(filepath.Join("testdata", "traces", file))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var out [][]byte
	for first := true; sc.Scan(); first = false {
		if first {
			continue
		}
		var c struct{ D string }
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		b, err := base64.StdEncoding.DecodeString(c.D)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	return out
}

// encodeRow writes a row the way scripts/gen-go-pty.ts does: runs of [text, style, cells].
func encodeRow(row []Cell) string {
	type run struct {
		text, key string
		n         int
	}
	var runs []run
	keys := make([][2]string, len(row))
	for i, c := range row {
		ch := c.Ch
		if c.W == 0 {
			ch = ""
		} else if ch == "" {
			ch = " "
		}
		fg := c.Fg
		if ch == " " && !strings.ContainsAny(c.Flags, "urs") {
			fg = "-"
		}
		keys[i] = [2]string{ch, fmt.Sprintf("%d %s %s %s", c.W, fg, c.Bg, c.Flags)}
	}
	end := len(keys)
	for end > 0 && keys[end-1] == [2]string{" ", "1 - d "} {
		end--
	}
	for _, k := range keys[:end] {
		if n := len(runs); n > 0 && runs[n-1].key == k[1] {
			runs[n-1].text += k[0]
			runs[n-1].n++
		} else {
			runs = append(runs, run{k[0], k[1], 1})
		}
	}
	out := make([]any, len(runs))
	for i, r := range runs {
		out[i] = []any{r.text, r.key, r.n}
	}
	return compact(out)
}

// compact encodes a row the one way both sides of the comparison use.
func compact(row []any) string {
	b, _ := json.Marshal(row)
	return string(b)
}

func scrollSum(lines []string) string {
	h := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(h[:])
}

// compare reports how g differs from what xterm.js showed: want rows, cursor, alt and scrollback.
func compare(g Grid, want []string, c *check, title bool) []string {
	var bad []string
	for y, w := range want {
		if got := encodeRow(g.Screen[y]); got != w {
			bad = append(bad, fmt.Sprintf("row %d\n  want %s\n  got  %s", y, w, got))
		}
	}
	if g.Cursor != c.Cursor {
		bad = append(bad, fmt.Sprintf("cursor want %v got %v", c.Cursor, g.Cursor))
	}
	if g.Alt != c.Alt {
		bad = append(bad, fmt.Sprintf("alt want %v got %v", c.Alt, g.Alt))
	}
	if title && g.Title != c.Title {
		bad = append(bad, fmt.Sprintf("title want %q got %q", c.Title, g.Title))
	}
	if len(g.Scrollback) != c.Scrollback.Lines || scrollSum(g.Scrollback) != c.Scrollback.Sha256 {
		bad = append(bad, fmt.Sprintf("scrollback want %d lines got %d (or different text)", c.Scrollback.Lines, len(g.Scrollback)))
	}
	return bad
}

var update = flag.Bool("update", false, "rewrite testdata/snapshots.json")

// A snapshot kept in testdata/snapshots.json: tests/go-pty.test.ts replays each in xterm.js, the
// terminal a browser attaching gets it in, and checks it shows the case's screen at that check.
type keptSnapshot struct {
	Case  string `json:"case"`
	Check int    `json:"check"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
	Snap  string `json:"snap"`
}

// Every case of screens.json, fed to a Screen: at each check its screen must be xterm.js's, cell
// for cell, and so must a fresh Screen's fed its snapshot (what a browser attaching gets).
func TestScreensMatchXterm(t *testing.T) {
	var kept []keptSnapshot
	raw, err := os.ReadFile(filepath.Join("testdata", "screens.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []screenCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 10 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, sc := range cases {
		var last *keptSnapshot
		t.Run(sc.Name, func(t *testing.T) {
			var chunks [][]byte
			if sc.Trace != "" {
				chunks = readChunks(t, sc.Trace)
			}
			s := NewScreen(sc.Cols, sc.Rows)
			defer s.Close()
			cols, rows := sc.Cols, sc.Rows
			var want []string
			next, checks := 0, 0
			for _, st := range sc.Steps {
				switch {
				case st.Check != nil:
					checks++
					c := st.Check
					for len(want) < rows {
						want = append(want, "[]")
					}
					want = want[:rows]
					for k, r := range c.Rows {
						y, _ := strconv.Atoi(k)
						want[y] = compact(r)
					}
					if bad := compare(s.Grid(), want, c, true); len(bad) > 0 {
						t.Fatalf("check %d (after %d chunks):\n%s", checks, next, strings.Join(bad, "\n"))
					}
					snap := s.Snapshot()
					k := keptSnapshot{sc.Name, checks, cols, rows, snap}
					// Kept: the first check on an alternate screen and the last one.
					if c.Alt && (len(kept) == 0 || kept[len(kept)-1].Case != sc.Name) {
						kept = append(kept, k)
					}
					last = &k
					r := NewScreen(cols, rows)
					r.Write([]byte(snap))
					g := r.Grid()
					r.Close()
					if bad := compare(g, want, c, false); len(bad) > 0 {
						t.Fatalf("snapshot replayed, check %d (after %d chunks):\n%s", checks, next, strings.Join(bad, "\n"))
					}
				case st.Write != nil:
					s.Write([]byte(*st.Write))
				case st.Resize != nil:
					cols, rows = st.Resize[0], st.Resize[1]
					s.Resize(cols, rows)
				default:
					for i := 0; i < st.Feed; i++ {
						s.Write(chunks[next])
						next++
					}
				}
			}
			if checks == 0 {
				t.Fatal("no checks")
			}
		})
		if last != nil && (len(kept) == 0 || kept[len(kept)-1].Check != last.Check || kept[len(kept)-1].Case != sc.Name) {
			kept = append(kept, *last)
		}
	}
	lines := make([]string, len(kept))
	for i, k := range kept {
		b, _ := json.Marshal(k)
		lines[i] = string(b)
	}
	got := "[\n" + strings.Join(lines, ",\n") + "\n]\n"
	path := filepath.Join("testdata", "snapshots.json")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if old, _ := os.ReadFile(path); string(old) != got && !t.Failed() {
		t.Errorf("%s is out of date: go test ./internal/pty -run ScreensMatchXterm -update", path)
	}
}

func TestBusyFollowsProgressReports(t *testing.T) {
	s := NewScreen(20, 2)
	defer s.Close()
	for _, c := range []struct {
		in   string
		busy bool
	}{
		{"\x1b]9;4;3\x07", true},
		{"\x1b]9;4;0\x07", false},
		{"\x1b]9;4;1;50\x1b\\", true},
		{"\x1b]9;hello\x07", true}, // a notification, not progress
		{"\x1b]9;4;0;0\x07", false},
	} {
		s.Write([]byte(c.in))
		if s.Busy() != c.busy {
			t.Errorf("after %q busy = %v", c.in, s.Busy())
		}
	}
}

func TestSnapshotKeepsModesAndLinks(t *testing.T) {
	s := NewScreen(30, 3)
	defer s.Close()
	s.Write([]byte("\x1b[?1h\x1b[?2004h\x1b[?1000h\x1b[?1006h\x1b[?25l\x1b]8;;https://x.test\x1b\\link\x1b]8;;\x1b\\ plain"))
	snap := s.Snapshot()
	for _, want := range []string{"\x1b[?1h", "\x1b[?2004h", "\x1b[?1000h", "\x1b[?1006h", "\x1b[?25l", "\x1b]8;;https://x.test\x1b\\"} {
		if !strings.Contains(snap, want) {
			t.Errorf("snapshot %q lacks %q", snap, want)
		}
	}
	// The widest mouse tracking set wins, as it does in xterm.js, and a full reset clears them.
	s.Write([]byte("\x1b[?1003h"))
	if snap := s.Snapshot(); !strings.Contains(snap, "\x1b[?1003h") || strings.Contains(snap, "\x1b[?1000h") {
		t.Errorf("mouse modes: %q", snap)
	}
	s.Write([]byte("\x1bc"))
	if snap := s.Snapshot(); regexp.MustCompile(`\x1b\[\?(1|2004|1000|1003|1006|25)[hl]`).MatchString(snap) {
		t.Errorf("modes left after a reset: %q", snap)
	}
}

func TestSnapshotKeepsTheScrollRegion(t *testing.T) {
	s := NewScreen(20, 6)
	defer s.Close()
	s.Write([]byte("\x1b[2;5r\x1b[3;4Hx"))
	snap := s.Snapshot()
	if !strings.Contains(snap, "\x1b[2;5r\x1b[3;5H") {
		t.Fatalf("snapshot %q", snap)
	}
	// Replayed, a line fed at the region's bottom scrolls only the region.
	r := NewScreen(20, 6)
	defer r.Close()
	r.Write([]byte(snap + "\x1b[1;1Htop\x1b[6;1Hbottom\x1b[5;1H\n"))
	if g := r.Grid(); Text(g.Screen[0]) != "top" || Text(g.Screen[5]) != "bottom" {
		t.Fatalf("region lost: %q", r.ScreenText())
	}
	full := NewScreen(20, 6)
	defer full.Close()
	if strings.Contains(full.Snapshot(), "r\x1b[") {
		t.Fatalf("a whole-screen region is written: %q", full.Snapshot())
	}
}

func TestTextFromAMark(t *testing.T) {
	s := NewScreen(20, 4)
	defer s.Close()
	s.Write([]byte("Not logged in\r\nold\r\n"))
	m := s.Mark()
	s.Write([]byte("new run\r\n"))
	if got := s.TextFrom(m); got != "new run\n" {
		t.Fatalf("%q", got)
	}
	// It stays on its line as that scrolls up, and past the top it's the whole screen.
	s.Write([]byte("a\r\nb\r\n"))
	if got := s.TextFrom(m); got != "new run\na\nb\n" {
		t.Fatalf("%q", got)
	}
	s.Write([]byte("c\r\nd\r\n"))
	if got := s.TextFrom(m); got != "b\nc\nd\n" {
		t.Fatalf("%q", got)
	}
	// Old lines dropping off a full scrollback don't move it.
	f := NewScreen(20, 3)
	defer f.Close()
	for range Scrollback + 10 {
		f.Write([]byte("x\r\n"))
	}
	m = f.Mark()
	f.Write([]byte("Press any key\r\n"))
	if got := f.TextFrom(m); got != "Press any key\n" {
		t.Fatalf("%q", got)
	}
	if strings.Contains(f.TextFrom(m), "x") {
		t.Fatalf("old output: %q", f.TextFrom(m))
	}
}
