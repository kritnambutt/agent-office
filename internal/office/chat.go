package office

// The office chat, kept in .agent-office/chat.jsonl (a line per message) so a restart doesn't wipe
// it (ChatLog in src/server/history.ts).

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// chatKeep is how many chat lines the office keeps, across restarts.
const chatKeep = 1000

type chatLog struct {
	lines []protocol.ChatLine
	file  string
	// fileLines is how many lines the file has. It only grows between rewrites, which trim it back to chatKeep.
	fileLines int
}

func newChatLog(dataDir string) *chatLog {
	c := &chatLog{file: filepath.Join(dataDir, "chat.jsonl")}
	c.load()
	return c
}

func (c *chatLog) recent(n int) []protocol.ChatLine {
	return append([]protocol.ChatLine{}, c.lines[max(0, len(c.lines)-n):]...)
}

func (c *chatLog) add(line protocol.ChatLine) {
	c.lines = append(c.lines, line)
	if len(c.lines) > chatKeep {
		c.lines = c.lines[len(c.lines)-chatKeep:]
	}
	if c.fileLines >= chatKeep*2 {
		c.rewrite()
		return
	}
	f, err := os.OpenFile(c.file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return // disk issues shouldn't take the office down
	}
	defer f.Close()
	if _, err := f.Write(append(encode(line), '\n')); err == nil {
		c.fileLines++
	}
}

func (c *chatLog) load() {
	b, err := os.ReadFile(c.file)
	if err != nil {
		return
	}
	var raw []string
	for _, s := range strings.Split(string(b), "\n") {
		if s != "" {
			raw = append(raw, s)
		}
	}
	for _, s := range raw {
		var l map[string]any
		if json.Unmarshal([]byte(s), &l) != nil {
			continue // a torn last line (the office died mid-write) is skipped
		}
		text, ok1 := l["text"].(string)
		name, ok2 := l["name"].(string)
		at, ok3 := l["at"].(float64)
		if !ok1 || !ok2 || !ok3 {
			continue
		}
		line := protocol.ChatLine{Name: name, Color: "#4f86f7", Text: text, At: at}
		if from, ok := l["from"].(string); ok {
			line.From = from
		}
		if color, ok := l["color"].(string); ok {
			line.Color = color
		}
		if l["account"] == true {
			yes := true
			line.Account = &yes
		}
		c.lines = append(c.lines, line)
	}
	c.fileLines = len(raw)
	if len(c.lines) > chatKeep || len(c.lines) != len(raw) {
		c.lines = c.lines[max(0, len(c.lines)-chatKeep):]
		c.rewrite()
	}
}

func (c *chatLog) rewrite() {
	var b bytes.Buffer
	for _, l := range c.lines {
		b.Write(encode(l))
		b.WriteByte('\n')
	}
	if os.WriteFile(c.file, b.Bytes(), 0o600) == nil {
		c.fileLines = len(c.lines)
	}
}
