package toys

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/shared"
)

const (
	// wbSaveDelay is how long after the last stroke the drawing is written to disk.
	wbSaveDelay = 2 * time.Second
	// tombstoneFor is how long deleted elements are kept, so the deletion reaches anyone who still has them.
	tombstoneFor = 7 * 24 * time.Hour
)

var wbID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// Element is one Excalidraw element as someone drew it: kept whole, as JSON, with what the board
// merges by read out of it.
type Element struct {
	ID           string
	Version      float64
	VersionNonce float64
	Deleted      bool
	Index        string
	Updated      float64
	FileID       string
	JSON         json.RawMessage
}

func (e Element) MarshalJSON() ([]byte, error) { return e.JSON, nil }

// newer is whether a should replace b, the way Excalidraw's live collaboration merges.
func newer(a Element, b *Element) bool {
	return b == nil || a.Version > b.Version || (a.Version == b.Version && a.VersionNonce < b.VersionNonce)
}

// CheckElement reads an element someone sent, or says it isn't one (checkElement in
// src/shared/whiteboard.ts).
func CheckElement(raw json.RawMessage) (Element, bool) {
	var e map[string]any
	if json.Unmarshal(raw, &e) != nil || e == nil {
		return Element{}, false
	}
	id, _ := e["id"].(string)
	typ, _ := e["type"].(string)
	if !wbID.MatchString(id) || typ == "" || utf16Len(typ) > 32 || typ == "selection" {
		return Element{}, false
	}
	v, ok := e["version"].(float64)
	if !ok || v != math.Trunc(v) || math.Abs(v) > 1<<53-1 || v < 1 {
		return Element{}, false
	}
	nonce, ok := e["versionNonce"].(float64)
	if !ok {
		return Element{}, false
	}
	el := Element{ID: id, Version: v, VersionNonce: nonce}
	if d, has := e["isDeleted"]; has {
		b, ok := d.(bool)
		if !ok {
			return Element{}, false
		}
		el.Deleted = b
	}
	if x, has := e["index"]; has && x != nil {
		s, ok := x.(string)
		if !ok || utf16Len(s) > 200 {
			return Element{}, false
		}
		el.Index = s
	}
	if x, has := e["fileId"]; has && x != nil {
		s, ok := x.(string)
		if !ok || !wbID.MatchString(s) {
			return Element{}, false
		}
		el.FileID = s
	}
	el.Updated, _ = e["updated"].(float64)
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return Element{}, false
	}
	el.JSON = b.Bytes()
	return el, true
}

// byIndex is the stacking order: by fractional index, those without one on top.
func byIndex(a, b Element) int {
	x, y := a.Index, b.Index
	if x == y {
		return strings.Compare(a.ID, b.ID)
	}
	if x == "" {
		return 1
	}
	if y == "" {
		return -1
	}
	return strings.Compare(x, y)
}

// WbFile is a picture on the whiteboard.
type WbFile struct {
	ID       string  `json:"id"`
	MimeType string  `json:"mimeType"`
	DataURL  string  `json:"dataURL"`
	Created  float64 `json:"created"`
}

// CheckFile reads a picture someone put on the board, or says why it won't do.
func CheckFile(raw []byte) (WbFile, string) {
	var f map[string]any
	if json.Unmarshal(raw, &f) != nil || f == nil {
		return WbFile{}, "Bad picture"
	}
	id, _ := f["id"].(string)
	if !wbID.MatchString(id) {
		return WbFile{}, "Bad picture id"
	}
	mt, _ := f["mimeType"].(string)
	if !slices.Contains(shared.WbImageTypes, mt) {
		return WbFile{}, "The whiteboard only takes pictures (PNG, JPEG, GIF, WebP, SVG…)"
	}
	data, ok := f["dataURL"].(string)
	if !ok || !strings.HasPrefix(data, "data:"+mt) {
		return WbFile{}, "Bad picture data"
	}
	if utf16Len(data) > shared.WbMaxFileBytes {
		return WbFile{}, "That picture is too big for the whiteboard (over 6 MB)"
	}
	created, ok := f["created"].(float64)
	if !ok {
		created = float64(time.Now().UnixMilli())
	}
	return WbFile{ID: id, MimeType: mt, DataURL: data, Created: created}, ""
}

// Whiteboard is a floor's whiteboard: the Excalidraw elements everyone drew, merged by version,
// and the pictures on it, kept in the floor's whiteboard folder (elements.json, and files/<id>.json).
// It has a lock of its own, as its save timer fires outside the office's.
type Whiteboard struct {
	mu        sync.Mutex
	elements  map[string]Element
	bytes     int
	files     map[string]int
	fileBytes int
	dir       string
	saveTimer *time.Timer
}

func OpenWhiteboard(dataDir string) *Whiteboard {
	w := &Whiteboard{elements: map[string]Element{}, files: map[string]int{}, dir: filepath.Join(dataDir, "whiteboard")}
	w.load()
	return w
}

func (w *Whiteboard) filesDir() string { return filepath.Join(w.dir, "files") }

// Scene is every element, deleted ones too, bottom of the stack first.
func (w *Whiteboard) Scene() []Element {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.scene()
}

func (w *Whiteboard) scene() []Element {
	out := make([]Element, 0, len(w.elements))
	for _, e := range w.elements {
		out = append(out, e)
	}
	slices.SortFunc(out, byIndex)
	return out
}

// Apply takes in someone's changes: each element that's newer than the board's copy replaces it.
// It gives back the ones that went in, and why some didn't when the board is full.
func (w *Whiteboard) Apply(raw []json.RawMessage) ([]Element, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	accepted := []Element{}
	var why string
	for _, item := range raw {
		el, ok := CheckElement(item)
		if !ok {
			continue
		}
		var had *Element
		if h, ok := w.elements[el.ID]; ok {
			had = &h
		}
		if !newer(el, had) {
			continue
		}
		size := len(el.JSON)
		if size > shared.WbMaxElementBytes {
			why = "That drawing is too big for the whiteboard. Try it in smaller pieces."
			continue
		}
		old := 0
		if had != nil {
			old = len(had.JSON)
		}
		if had == nil && len(w.elements) >= shared.WbMaxElements {
			w.forgetDeleted(1)
		}
		if w.bytes-old+size > shared.WbMaxBytes {
			w.forgetDeleted(math.MaxInt)
		}
		if _, still := w.elements[el.ID]; !still {
			old = 0
		}
		if (had == nil && len(w.elements) >= shared.WbMaxElements) || w.bytes-old+size > shared.WbMaxBytes {
			why = "The whiteboard is full. Clear some of it to draw more."
			continue
		}
		w.bytes += size - old
		w.elements[el.ID] = el
		accepted = append(accepted, el)
	}
	if len(accepted) > 0 && w.saveTimer == nil {
		w.saveTimer = time.AfterFunc(wbSaveDelay, func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.saveTimer = nil
			w.save()
		})
	}
	return accepted, why
}

// forgetDeleted makes room by forgetting up to n deleted elements, the longest-deleted first.
func (w *Whiteboard) forgetDeleted(n int) {
	var gone []Element
	for _, e := range w.elements {
		if e.Deleted {
			gone = append(gone, e)
		}
	}
	slices.SortStableFunc(gone, func(a, b Element) int {
		if a.Updated != b.Updated {
			if a.Updated < b.Updated {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	for i, e := range gone {
		if i >= n {
			break
		}
		w.bytes -= len(e.JSON)
		delete(w.elements, e.ID)
	}
}

// File is a picture on the board, from disk.
func (w *Whiteboard) File(id string) (WbFile, bool) {
	w.mu.Lock()
	_, ok := w.files[id]
	w.mu.Unlock()
	if !ok {
		return WbFile{}, false
	}
	b, err := os.ReadFile(filepath.Join(w.filesDir(), id+".json"))
	if err != nil {
		return WbFile{}, false
	}
	f, why := CheckFile(b)
	return f, why == ""
}

// AddFile keeps a picture someone put on the board. A picture with the same id is already there:
// it's the same picture.
func (w *Whiteboard) AddFile(raw []byte) string {
	f, why := CheckFile(raw)
	if why != "" {
		return why
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.files[f.ID]; ok {
		return ""
	}
	b, _ := json.Marshal(f)
	if w.fileBytes+len(b) > shared.WbMaxFilesBytes {
		w.forgetUnusedFiles()
	}
	if w.fileBytes+len(b) > shared.WbMaxFilesBytes {
		return "The whiteboard has too many pictures on it. Delete some first."
	}
	if os.MkdirAll(w.filesDir(), 0o700) != nil || os.WriteFile(filepath.Join(w.filesDir(), f.ID+".json"), b, 0o600) != nil {
		return "Couldn't save the picture on the office's machine"
	}
	w.files[f.ID] = len(b)
	w.fileBytes += len(b)
	return ""
}

// Flush writes the drawing to disk now, if it has changed since.
func (w *Whiteboard) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.saveTimer == nil {
		return
	}
	w.saveTimer.Stop()
	w.saveTimer = nil
	w.save()
}

// forgetUnusedFiles drops pictures no element shows any more, deleted elements included (an undo
// can bring those back).
func (w *Whiteboard) forgetUnusedFiles() {
	used := map[string]bool{}
	for _, e := range w.elements {
		if e.FileID != "" {
			used[e.FileID] = true
		}
	}
	for id, size := range w.files {
		if used[id] {
			continue
		}
		if os.Remove(filepath.Join(w.filesDir(), id+".json")) != nil {
			continue
		}
		delete(w.files, id)
		w.fileBytes -= size
	}
}

func (w *Whiteboard) save() {
	if os.MkdirAll(w.dir, 0o700) != nil {
		return
	}
	b, _ := json.Marshal(w.scene())
	// Written aside and moved into place, so a crash mid-write can't leave half a drawing.
	file := filepath.Join(w.dir, "elements.json")
	if os.WriteFile(file+".tmp", b, 0o600) == nil {
		_ = os.Rename(file+".tmp", file)
	}
}

func (w *Whiteboard) load() {
	if b, err := os.ReadFile(filepath.Join(w.dir, "elements.json")); err == nil {
		var saved []json.RawMessage
		if json.Unmarshal(b, &saved) == nil {
			now := float64(time.Now().UnixMilli())
			for _, item := range saved {
				el, ok := CheckElement(item)
				if !ok || (el.Deleted && now-el.Updated > float64(tombstoneFor.Milliseconds())) {
					continue
				}
				w.elements[el.ID] = el
				w.bytes += len(el.JSON)
			}
		}
	}
	if names, err := os.ReadDir(w.filesDir()); err == nil {
		for _, n := range names {
			name := n.Name()
			if !strings.HasSuffix(name, ".json") {
				continue
			}
			if info, err := n.Info(); err == nil {
				w.files[strings.TrimSuffix(name, ".json")] = int(info.Size())
				w.fileBytes += int(info.Size())
			}
		}
	}
	w.forgetUnusedFiles()
}
