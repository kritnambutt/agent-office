package code

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Cache keeps files' symbols on disk, keyed by the file's path and a hash of what it holds, so an
// outline of a file that hasn't changed needs no language server, not even after a restart. A
// floor keeps one in its data folder (code-cache/); a nil Cache keeps nothing.
type Cache struct {
	Dir string
}

// cacheMost is how many files' symbols a cache keeps: past it, the oldest half go.
const cacheMost = 4000

func (c *Cache) key(file string, text []byte) string {
	h := sha256.New()
	h.Write([]byte(file))
	h.Write([]byte{0})
	h.Write(text)
	return hex.EncodeToString(h.Sum(nil))
}

func (c *Cache) get(key string) ([]DocumentSymbol, bool) {
	if c == nil || c.Dir == "" {
		return nil, false
	}
	b, err := os.ReadFile(filepath.Join(c.Dir, key+".json"))
	if err != nil {
		return nil, false
	}
	var syms []DocumentSymbol
	if json.Unmarshal(b, &syms) != nil {
		return nil, false
	}
	return syms, true
}

func (c *Cache) put(key string, syms []DocumentSymbol) {
	if c == nil || c.Dir == "" {
		return
	}
	b, err := json.Marshal(syms)
	if err != nil || os.MkdirAll(c.Dir, 0o700) != nil {
		return
	}
	tmp := filepath.Join(c.Dir, key+".tmp")
	if os.WriteFile(tmp, b, 0o600) != nil || os.Rename(tmp, filepath.Join(c.Dir, key+".json")) != nil {
		_ = os.Remove(tmp)
		return
	}
	// One write in 64 or so looks at the size: keys are hashes, so the first byte is as good as a dice.
	if key[:2] < "04" {
		c.trim(cacheMost)
	}
}

// trim takes the cache down to half of most when it holds more.
func (c *Cache) trim(most int) {
	entries, err := os.ReadDir(c.Dir)
	if err != nil || len(entries) <= most {
		return
	}
	type aged struct {
		name string
		at   time.Time
	}
	var all []aged
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			all = append(all, aged{e.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b aged) int { return a.at.Compare(b.at) })
	for _, a := range all[:len(all)-most/2] {
		_ = os.Remove(filepath.Join(c.Dir, a.name))
	}
}

// symbols is file's symbols: from the cache when the file is as it was, or else from its language
// server, which the cache then keeps.
func (t Tools) symbols(ctx context.Context, file string) ([]DocumentSymbol, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	key := t.Cache.key(file, text)
	if syms, ok := t.Cache.get(key); ok {
		return syms, nil
	}
	s, err := t.server(ctx, file)
	if err != nil {
		return nil, err
	}
	syms, err := s.Symbols(ctx, file)
	if err != nil {
		return nil, err
	}
	if syms == nil {
		syms = []DocumentSymbol{}
	}
	t.Cache.put(key, syms)
	return syms, nil
}
