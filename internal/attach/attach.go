// Package attach keeps the files attached to a new session's prompt in the harness's composer:
// dragged in, pasted or picked in a browser, sent to the office, and kept on its machine in
// <data>/attachments so the agent can open them by path. The prompt names where each one is.
// (Files picked with the desktop app's own file picker are already on this computer and aren't
// copied.) Nothing says when a session is done with one, so they're kept a while and then go.
package attach

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/kritnambutt/hive-deck/internal/workers"
)

// MaxBytes is the biggest file that can be attached: room for a long screen recording.
const MaxBytes int64 = 2 << 30

// KeepFor is how long an attached file is kept before it's tidied away.
const KeepFor = 30 * 24 * time.Hour

// ErrTooLarge is a file over MaxBytes.
var ErrTooLarge = errors.New("too large")

// Dir is where a data folder keeps attached files.
func Dir(dataDir string) string { return filepath.Join(dataDir, "attachments") }

// Keep writes body to a new file in dir named after name (made safe to type, as a terminal drop's
// is), at most limit bytes, and says where it is. A file cut short or over the limit is removed.
func Keep(dir, name, typ string, body io.Reader, limit int64) (string, int64, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	Prune(dir, time.Now().Add(-KeepFor))
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	// A folder of its own keeps the name as it came, so the agent and the chip both read it plainly.
	sub := filepath.Join(dir, time.Now().Format("20060102")+"-"+hex.EncodeToString(b))
	if err := os.Mkdir(sub, 0o700); err != nil {
		return "", 0, err
	}
	file := filepath.Join(sub, workers.DropName(name, typ))
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		os.RemoveAll(sub)
		return "", 0, err
	}
	n, err := io.Copy(f, io.LimitReader(body, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = ErrTooLarge
	}
	if err != nil {
		os.RemoveAll(sub)
		return "", 0, err
	}
	return file, n, nil
}

// Prune removes what was attached before cutoff.
func Prune(dir string, cutoff time.Time) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && info.ModTime().Before(cutoff) {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}
