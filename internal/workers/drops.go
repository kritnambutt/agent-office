package workers

// Files dropped or pasted into a worker's terminal from a browser, kept in <data>/drops/<worker id>/
// so the program there can open them by path. They go with the worker.

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/kritnambutt/agent-office/internal/pty"
)

// DropMaxBytes is the biggest file a terminal takes.
const DropMaxBytes = 25 * 1024 * 1024

// pictureExt is the name ending a picture dropped without one gets, so the agent can tell it's a picture.
var pictureExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

var (
	dropWorkerID = regexp.MustCompile(`^[\w-]{1,64}$`)
	extJunk      = regexp.MustCompile(`[^.a-z0-9]`)
	stemJunk     = regexp.MustCompile(`[^\w.-]+`)
	stemEnds     = regexp.MustCompile(`^[-.]+|[-.]+$`)
)

func (m *Manager) dropsDir() string { return filepath.Join(m.o.DataDir, "drops") }

func (m *Manager) dropFolder(id string) string {
	if !dropWorkerID.MatchString(id) {
		return ""
	}
	return filepath.Join(m.dropsDir(), id)
}

// Drop keeps a file dropped into a worker's terminal; where it is now, or "" if it couldn't be.
func (m *Manager) Drop(id, name, typ string, body []byte) string {
	m.mu.Lock()
	_, ok := m.workers[id]
	m.mu.Unlock()
	dir := m.dropFolder(id)
	if !ok || dir == "" {
		return ""
	}
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	file := filepath.Join(dir, hex.EncodeToString(b)+"-"+DropName(name, typ))
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ""
	}
	_, err = f.Write(body)
	if cerr := f.Close(); err != nil || cerr != nil {
		os.Remove(file)
		return ""
	}
	return file
}

func (m *Manager) removeDrops(id string) {
	if dir := m.dropFolder(id); dir != "" {
		os.RemoveAll(dir)
	}
}

// pruneDrops deletes what was dropped for workers no longer at a desk.
func (m *Manager) pruneDrops() {
	entries, _ := os.ReadDir(m.dropsDir())
	for _, e := range entries {
		if _, ok := m.workers[e.Name()]; !ok {
			m.removeDrops(e.Name())
		}
	}
}

// DropName is a dropped file's name, safe to type into a terminal: its letters and digits kept,
// anything else a dash, and a picture's name ending added when it came without one (a pasted
// screenshot can).
func DropName(name, typ string) string {
	base := name
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	dot := strings.LastIndex(base, ".")
	ext, stem := "", base
	if dot > 0 {
		ext = cutUnits(extJunk.ReplaceAllString(strings.ToLower(base[dot:]), ""), 12)
		stem = base[:dot]
	}
	var b strings.Builder
	for _, r := range norm.NFKD.String(stem) {
		if !unicode.Is(unicode.M, r) {
			b.WriteRune(r)
		}
	}
	stem = cutUnits(stemEnds.ReplaceAllString(stemJunk.ReplaceAllString(b.String(), "-"), ""), 80)
	if stem == "" {
		stem = "file"
	}
	if len(ext) > 1 {
		return stem + ext
	}
	mime := strings.ToLower(strings.TrimSpace(strings.Split(typ, ";")[0]))
	return stem + pictureExt[mime]
}

// TerminalHit is a line of a worker's terminal that a search found.
type TerminalHit struct {
	WorkerID string `json:"workerId"`
	pty.Hit
}

// Search is the lines of every worker's terminal holding needle (a search.Key), newest first, at
// most perWorker each.
func (m *Manager) Search(needle string, perWorker int) (hits []TerminalHit, more bool) {
	m.mu.Lock()
	type one struct {
		id     string
		screen *pty.Screen
	}
	var all []one
	for _, w := range m.list() {
		if w.screen != nil {
			all = append(all, one{w.info.Id, w.screen})
		}
	}
	m.mu.Unlock()
	hits = []TerminalHit{}
	for _, w := range all {
		found, over := w.screen.Search(needle, perWorker)
		more = more || over
		for _, h := range found {
			hits = append(hits, TerminalHit{WorkerID: w.id, Hit: h})
		}
	}
	return hits, more
}
