// vtcheck feeds a recorded PTY trace into a Go terminal emulator and prints, at the given
// checkpoints, the screen it holds and the snapshot the office would hand a browser for it.
// compare.mjs checks both against xterm.js, the emulator the office uses today.
//
//	go run . -emu charm -trace ../traces/vim.jsonl -at 3,10,25
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Cell is one screen cell, the way compare.mjs writes cells from xterm.js:
// [chars, width, fg, bg, flags] with colours "d", "p:N" or "rgb:rrggbb".
type Cell struct {
	Ch    string
	W     int
	Fg    string
	Bg    string
	Flags string
	Link  string // OSC 8 hyperlink; not in the JSON, xterm.js shows links as underlined
}

func (c Cell) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{c.Ch, c.W, c.Fg, c.Bg, c.Flags})
}

// Grid is what an emulator holds at one moment.
type Grid struct {
	Cols       int      `json:"cols"`
	Rows       int      `json:"rows"`
	Alt        bool     `json:"alt"`
	Cursor     [2]int   `json:"cursor"`
	Title      string   `json:"title"`
	Screen     [][]Cell `json:"screen"`
	Scrollback []string `json:"scrollback"`
}

// Emu is the part of an emulator the office's PTY host needs.
type Emu interface {
	Write(p []byte)
	Grid() Grid
	// Snapshot is what a fresh xterm.js replays to show the same screen and scrollback.
	Snapshot() string
}

type trace struct {
	Cols, Rows int
	Chunks     [][]byte
}

func readTrace(path string) (trace, error) {
	f, err := os.Open(path)
	if err != nil {
		return trace{}, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var t trace
	first := true
	for sc.Scan() {
		if first {
			first = false
			if err := json.Unmarshal(sc.Bytes(), &t); err != nil {
				return t, err
			}
			continue
		}
		var c struct{ D string }
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			return t, err
		}
		b, err := base64.StdEncoding.DecodeString(c.D)
		if err != nil {
			return t, err
		}
		t.Chunks = append(t.Chunks, b)
	}
	return t, sc.Err()
}

var emulators = map[string]func(cols, rows int) Emu{}

func main() {
	emu := flag.String("emu", "charm", "emulator: charm, unixshells, vt10x")
	path := flag.String("trace", "", "trace .jsonl from record.mjs")
	at := flag.String("at", "", "checkpoints: chunk counts, comma separated (default: the end)")
	bench := flag.Int("bench", 0, "instead: feed the trace this many times and print MB/s")
	flag.Parse()
	t, err := readTrace(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	mk, ok := emulators[*emu]
	if !ok {
		fmt.Fprintln(os.Stderr, "unknown emulator", *emu)
		os.Exit(2)
	}
	points := []int{len(t.Chunks)}
	if *at != "" {
		points = nil
		for _, s := range strings.Split(*at, ",") {
			n, _ := strconv.Atoi(s)
			points = append(points, n)
		}
	}
	e := mk(t.Cols, t.Rows)
	if *bench > 0 {
		n := 0
		start := time.Now()
		for i := 0; i < *bench; i++ {
			for _, c := range t.Chunks {
				e.Write(c)
				n += len(c)
			}
		}
		e.Snapshot()
		sec := time.Since(start).Seconds()
		fmt.Printf("%s: %.1f MB in %.2fs = %.1f MB/s (snapshot included)\n", *emu, float64(n)/1e6, sec, float64(n)/1e6/sec)
		return
	}
	type out struct {
		At   int    `json:"at"`
		Grid Grid   `json:"grid"`
		Snap string `json:"snap"`
	}
	var res []out
	done := 0
	for _, p := range points {
		for ; done < p && done < len(t.Chunks); done++ {
			e.Write(t.Chunks[done])
		}
		res = append(res, out{At: p, Grid: e.Grid(), Snap: e.Snapshot()})
	}
	json.NewEncoder(os.Stdout).Encode(res)
}
