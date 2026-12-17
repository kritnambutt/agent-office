// Package artifacts keeps the pages agents make for people: a styled document (Markdown) or a web
// page that runs (one HTML file), each in a folder of its own under the office's data,
// <data>/artifacts/<id>/ (meta.json and index.html or index.md). A worker publishes one with
// `office-artifact` (command.go) and publishing it again by its id replaces it. People see them in
// the harness, signed in (/a/<id>), and an artifact shared in public also answers anyone who has its
// link (/p/<token>), on the office and on the public-only listener Tailscale Funnel points at
// (public.go). Every page is served sandboxed (page.go): its script runs in an origin of its own, so
// it can't read the office's cookies or call its API.
package artifacts

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Kinds of artifact.
const (
	HTML     = "html"
	Markdown = "markdown"
)

// MaxSize is the most one artifact may hold, in bytes.
const MaxSize = 5 << 20

// Stale is how long an artifact goes unopened before Clear takes it.
const Stale = 90 * 24 * time.Hour

// openedEvery is how often opening an artifact is written down: once an hour is enough to tell stale ones.
const openedEvery = time.Hour

// Artifact is one artifact's meta.json, and what the harness lists.
type Artifact struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	// Floor is the project it was made on, and FloorName its name; Worker and By are who made it.
	Floor     string `json:"floor,omitempty"`
	FloorName string `json:"floorName,omitempty"`
	Worker    string `json:"worker,omitempty"`
	By        string `json:"by,omitempty"`
	// Created, Updated and Opened are Unix milliseconds; Opened is 0 until someone opens it.
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
	Opened  int64 `json:"opened,omitempty"`
	// Version counts publishes: 1 for a new one.
	Version int `json:"version"`
	Size    int `json:"size"`
	// Public is the token of its public link, "" while it's private.
	Public string `json:"public,omitempty"`
}

// Store is the office's artifacts.
type Store struct {
	dir string
	now func() time.Time

	mu    sync.Mutex
	items map[string]*Artifact
}

// ErrNotFound is an id or token the store doesn't have.
var ErrNotFound = errors.New("no such artifact")

// Open is the store kept in dir, loading what's there.
func Open(dir string) *Store {
	s := &Store{dir: dir, now: time.Now, items: map[string]*Artifact{}}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || !validID(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "meta.json"))
		var a Artifact
		if err != nil || json.Unmarshal(b, &a) != nil || a.ID != e.Name() {
			continue
		}
		s.items[a.ID] = &a
	}
	return s
}

var idPattern = regexp.MustCompile(`^[a-f0-9]{10}$`)

func validID(id string) bool { return idPattern.MatchString(id) }

// Publish is what a worker hands over: ID to replace one it made before, "" for a new one.
type Publish struct {
	ID, Title, Kind string
	Body            []byte
	Floor           string
	FloorName       string
	Worker, By      string
}

// Publish keeps a new artifact, or a new version of one, and returns it.
func (s *Store) Publish(p Publish) (Artifact, error) {
	p.Title = strings.TrimSpace(p.Title)
	switch {
	case len(p.Body) == 0:
		return Artifact{}, errors.New("the artifact is empty")
	case len(p.Body) > MaxSize:
		return Artifact{}, errors.New("an artifact can hold at most 5 MB: put pictures and data on the web, or make it smaller")
	case p.Kind != HTML && p.Kind != Markdown:
		return Artifact{}, errors.New(`kind is "html" or "markdown"`)
	case p.Title == "":
		return Artifact{}, errors.New("give the artifact a title")
	}
	if len([]rune(p.Title)) > 200 {
		p.Title = string([]rune(p.Title)[:200])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UnixMilli()
	var a Artifact
	if p.ID != "" {
		old, ok := s.items[p.ID]
		if !ok {
			return Artifact{}, ErrNotFound
		}
		a = *old
		a.Version++
	} else {
		a = Artifact{ID: newID(), Created: now, Version: 1}
		for s.items[a.ID] != nil {
			a.ID = newID()
		}
	}
	a.Title, a.Kind, a.Updated, a.Size = p.Title, p.Kind, now, len(p.Body)
	a.Floor, a.FloorName, a.Worker, a.By = p.Floor, p.FloorName, p.Worker, p.By
	dir := filepath.Join(s.dir, a.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Artifact{}, err
	}
	keep, drop := fileOf(a.Kind), fileOf(otherKind(a.Kind))
	if err := writeFile(filepath.Join(dir, keep), p.Body); err != nil {
		return Artifact{}, err
	}
	_ = os.Remove(filepath.Join(dir, drop))
	if err := s.save(&a); err != nil {
		return Artifact{}, err
	}
	s.items[a.ID] = &a
	return a, nil
}

// List is every artifact, the latest first.
func (s *Store) List() []Artifact {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Artifact, 0, len(s.items))
	for _, a := range s.items {
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b Artifact) int {
		if c := cmp.Compare(b.Updated, a.Updated); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Get is one artifact.
func (s *Store) Get(id string) (Artifact, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[id]
	if !ok {
		return Artifact{}, false
	}
	return *a, true
}

// ByToken is the artifact whose public link has this token.
func (s *Store) ByToken(token string) (Artifact, bool) {
	if len(token) < 20 {
		return Artifact{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.items {
		if a.Public != "" && a.Public == token {
			return *a, true
		}
	}
	return Artifact{}, false
}

// Content is an artifact's file as it was published.
func (s *Store) Content(id string) ([]byte, error) {
	a, ok := s.Get(id)
	if !ok {
		return nil, ErrNotFound
	}
	return os.ReadFile(filepath.Join(s.dir, id, fileOf(a.Kind)))
}

// Opened notes someone opened it, at most once an hour.
func (s *Store) Opened(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[id]
	now := s.now().UnixMilli()
	if !ok || now-a.Opened < openedEvery.Milliseconds() {
		return
	}
	a.Opened = now
	_ = s.save(a)
}

// Share makes it public with a new link, or private again (its old link stops working).
func (s *Store) Share(id string, public bool) (Artifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[id]
	if !ok {
		return Artifact{}, ErrNotFound
	}
	next := *a
	next.Public = ""
	if public {
		next.Public = a.Public
		if next.Public == "" {
			next.Public = newToken()
		}
	}
	if err := s.save(&next); err != nil {
		return Artifact{}, err
	}
	*a = next
	return next, nil
}

// Delete takes an artifact away, and its public link with it.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return ErrNotFound
	}
	if err := os.RemoveAll(filepath.Join(s.dir, id)); err != nil {
		return err
	}
	delete(s.items, id)
	return nil
}

// Clear deletes every private artifact nobody has opened (or changed) for Stale, and says which.
func (s *Store) Clear() []string {
	cutoff := s.now().Add(-Stale).UnixMilli()
	var gone []string
	for _, a := range s.List() {
		if a.Public == "" && max(a.Opened, a.Updated) < cutoff && s.Delete(a.ID) == nil {
			gone = append(gone, a.ID)
		}
	}
	return gone
}

// IsStale says Clear would take it.
func (s *Store) IsStale(a Artifact) bool {
	return a.Public == "" && max(a.Opened, a.Updated) < s.now().Add(-Stale).UnixMilli()
}

func (s *Store) save(a *Artifact) error {
	b, _ := json.MarshalIndent(a, "", "  ")
	return writeFile(filepath.Join(s.dir, a.ID, "meta.json"), b)
}

func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func fileOf(kind string) string {
	if kind == Markdown {
		return "index.md"
	}
	return "index.html"
}

func otherKind(kind string) string {
	if kind == Markdown {
		return HTML
	}
	return Markdown
}

func newID() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// KindOf is the kind for a file name: Markdown for .md and .markdown, HTML for .html and .htm, ""
// for anything else.
func KindOf(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown":
		return Markdown
	case ".html", ".htm":
		return HTML
	}
	return ""
}
