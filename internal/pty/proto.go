package pty

import (
	"bufio"
	"encoding/json"
	"io"
)

// Protocol is the version of the host's messages, the same as PTY_PROTOCOL in
// src/server/ptys.ts: the Go and Node offices and hosts talk to each other, so a terminal started
// under one office carries on under the other. Bump both whenever the messages change; an office
// that finds an older host stops it and starts its own.
const Protocol = 1

// SpawnOpts is a program to run in a new terminal.
type SpawnOpts struct {
	File string            `json:"file"`
	Args []string          `json:"args"`
	Cwd  string            `json:"cwd"`
	Env  map[string]string `json:"env"`
	Cols int               `json:"cols"`
	Rows int               `json:"rows"`
	// Output from before this process (a restored scrollback), for the host's copy of the screen.
	Prelude string `json:"prelude,omitempty"`
}

// Msg is one message between the office and the host, a line of JSON on the host's socket.
// To the host: hello, spawn, attach, write, resize, kill, stop. From it: ready, spawned,
// attached, gone, data, exit.
type Msg struct {
	T        string     `json:"t"`
	Token    string     `json:"token,omitempty"`
	Version  int        `json:"version,omitempty"`
	Sessions []string   `json:"sessions,omitempty"`
	ID       string     `json:"id,omitempty"`
	Opts     *SpawnOpts `json:"opts,omitempty"`
	Pid      int        `json:"pid,omitempty"`
	Data     string     `json:"data,omitempty"`
	Cols     int        `json:"cols,omitempty"`
	Rows     int        `json:"rows,omitempty"`
	Busy     bool       `json:"busy,omitempty"`
	Title    string     `json:"title,omitempty"`
	Snapshot string     `json:"snapshot,omitempty"`
	ExitCode *int       `json:"exitCode,omitempty"`
	Error    string     `json:"error,omitempty"`
}

// The ready message always lists its sessions, even none.
type readyMsg struct {
	T        string   `json:"t"`
	Version  int      `json:"version"`
	Sessions []string `json:"sessions"`
}

// The attached message always has every field.
type attachedMsg struct {
	T        string `json:"t"`
	ID       string `json:"id"`
	Pid      int    `json:"pid"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
	Busy     bool   `json:"busy"`
	Title    string `json:"title"`
	Snapshot string `json:"snapshot"`
}

// frame is a message as a line.
func frame(m any) []byte {
	b, _ := json.Marshal(m)
	return append(b, '\n')
}

// readMessages calls on with each message on r until it ends. Lines that aren't JSON are skipped,
// as src/server/ptys.ts's readMessages skips them.
func readMessages(r io.Reader, on func(Msg)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 1 {
			var m Msg
			if json.Unmarshal(line, &m) == nil {
				on(m)
			}
		}
		if err != nil {
			return err
		}
	}
}

func intp(n int) *int { return &n }
