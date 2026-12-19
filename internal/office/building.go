package office

// The building's floors as floors.json keeps them, and where new ones are cloned to.
// Adding, cloning and taking floors off are in addfloor.go.

import (
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/github"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/shared"
)

// FloorDef is a floor as floors.json keeps it.
type FloorDef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Repo is owner/name on GitHub.
	Repo string `json:"repo,omitzero"`
	Dir  string `json:"dir"`
	// Data is where the office keeps this floor's data, when not in its checkout's .agent-office.
	Data    string  `json:"data,omitzero"`
	Palette int     `json:"palette"`
	AddedBy string  `json:"addedBy"`
	AddedAt float64 `json:"addedAt"`
	// Scratch marks the office's own scratch folder, where sessions with no project work (scratch.go).
	Scratch bool `json:"scratch,omitzero"`
}

// dataDir is the folder the floor keeps its data in.
func (d FloorDef) dataDir() string {
	if d.Data != "" {
		return d.Data
	}
	return filepath.Join(d.Dir, ".agent-office")
}

// picked is a projects folder picked in ⚙️ Settings (or with --projects), as projects-folder.json keeps
// it; it's also what local-floor.json keeps about the checkout the office was started in, once taken off.
type picked struct {
	Dir string  `json:"dir"`
	By  string  `json:"by"`
	At  float64 `json:"at"`
}

// Building is the floors of the building, saved in <office>/.agent-office/floors.json. Its own lock
// guards it, since floors are added and cloned outside the office's.
type Building struct {
	dataDir, defaultProjectsDir string
	file, pickedFile, localFile string
	clonesFile, logsDir         string

	mu       sync.Mutex
	defs     []FloorDef
	picked   *picked
	localOff *picked
	// localID is the floor the checkout the office was started in is, while it is one.
	localID string
	// local is that checkout, and the repository it's a checkout of.
	local *localCheckout
	// cloning is the floors on their way, by lower-cased repo: not in floors.json until the clone is
	// there, but in cloning.json.
	cloning []*pendingFloor
	// cloneChanged hears when a clone gets further along; called with nothing locked.
	cloneChanged func()
	repos        *repoCache
	// gh runs the GitHub CLI as the office's own login.
	gh github.Runner
	// terminal is set by `agent-office setup`: clones run in the foreground, with gh's progress shown.
	terminal bool
}

type localCheckout struct{ dir, repo string }

func newBuilding(dataDir, defaultProjectsDir string) *Building {
	b := &Building{
		dataDir: dataDir, defaultProjectsDir: defaultProjectsDir,
		file:       filepath.Join(dataDir, "floors.json"),
		pickedFile: filepath.Join(dataDir, "projects-folder.json"),
		localFile:  filepath.Join(dataDir, "local-floor.json"),
		clonesFile: filepath.Join(dataDir, "cloning.json"),
		logsDir:    filepath.Join(dataDir, "clones"),
		gh:         github.Gh,
	}
	b.load()
	b.picked = loadPicked(b.pickedFile)
	b.localOff = loadPicked(b.localFile)
	return b
}

var floorIDRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

func (b *Building) load() {
	raw, err := os.ReadFile(b.file)
	if err != nil {
		return
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		log.Printf("agent-office: %s couldn't be read, so the building starts empty: %v", b.file, err)
		return
	}
	saved, _ := v.([]any)
	ids := map[string]bool{}
	for _, item := range saved {
		s, _ := item.(map[string]any)
		id, _ := s["id"].(string)
		dir, _ := s["dir"].(string)
		if !floorIDRe.MatchString(id) || ids[id] || !filepath.IsAbs(dir) {
			continue
		}
		ids[id] = true
		def := FloorDef{ID: id, Name: filepath.Base(dir), Repo: normalizeRepo(s["repo"]), Dir: dir, AddedBy: "?", AddedAt: nowMs()}
		if name, _ := s["name"].(string); name != "" {
			def.Name = jsSliceUnits(name, 100)
		}
		if data, _ := s["data"].(string); filepath.IsAbs(data) {
			def.Data = data
		}
		if p, ok := isInt(s["palette"]); ok && p >= 0 {
			def.Palette = p
		}
		if by, ok := s["addedBy"].(string); ok {
			def.AddedBy = by
		}
		if at, ok := s["addedAt"].(float64); ok {
			def.AddedAt = at
		}
		def.Scratch = s["scratch"] == true
		b.defs = append(b.defs, def)
	}
}

func loadPicked(file string) *picked {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var s map[string]any
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	dir, _ := s["dir"].(string)
	if !filepath.IsAbs(dir) {
		return nil
	}
	p := &picked{Dir: dir, By: "?", At: nowMs()}
	if by, ok := s["by"].(string); ok {
		p.By = by
	}
	if at, ok := s["at"].(float64); ok {
		p.At = at
	}
	return p
}

func (b *Building) save() {
	if err := writeJSON(b.file, b.defs); err != nil {
		log.Printf("agent-office: couldn't save the floors: %v", err)
	}
}

func (b *Building) list() []FloorDef {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.defs)
}

// projectsDir is where new floors are cloned; b.mu is held.
func (b *Building) projectsDir() string {
	if b.picked != nil {
		return b.picked.Dir
	}
	return b.defaultProjectsDir
}

func (b *Building) projectsDirState() protocol.ProjectsDirState {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := protocol.ProjectsDirState{Dir: tildify(b.projectsDir()), Custom: b.picked != nil}
	if b.picked != nil {
		s.By, s.At = &b.picked.By, &b.picked.At
	}
	return s
}

// ensureLocal makes the checkout the office was started in a floor, if it isn't one yet:
// `agent-office <dir>` has always meant that project. Once someone takes it off the building it
// stays off, until its repository is added again from the elevator.
func (b *Building) ensureLocal(dir, by string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	abs, _ := filepath.Abs(dir)
	for _, d := range b.defs {
		if da, _ := filepath.Abs(d.Dir); da == abs {
			b.localID = d.ID
			b.local = &localCheckout{abs, d.Repo}
			if b.local.repo == "" {
				b.local.repo = originRepo(abs)
			}
			b.setLocalOff(nil)
			return
		}
	}
	b.local = &localCheckout{abs, originRepo(abs)}
	if b.localOff != nil {
		if off, _ := filepath.Abs(b.localOff.Dir); off == abs {
			return
		}
	}
	// Named after its folder, as the office always called it, and keeping its data in its own .agent-office.
	def := b.newDef(filepath.Base(abs), b.local.repo, abs, by, false)
	b.defs = append([]FloorDef{def}, b.defs...)
	b.localID = def.ID
	b.save()
}

// isLocal says whether the office keeps its own data in this floor's checkout.
func (b *Building) isLocal(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return id != "" && id == b.localID
}

// setLocalOff keeps (or forgets) that the office's own checkout was taken off the building; b.mu is held.
func (b *Building) setLocalOff(off *picked) {
	if off == nil && b.localOff == nil {
		return
	}
	b.localOff = off
	if off == nil {
		os.Remove(b.localFile)
	} else if err := writeJSON(b.localFile, off); err != nil {
		log.Printf("agent-office: couldn't save %s: %v", b.localFile, err)
	}
}

var notIDChars = regexp.MustCompile(`[^a-z0-9]+`)

// newDef is a new floor's definition; central keeps its data in the office's folder (see
// newFloorData) rather than its checkout. b.mu is held.
func (b *Building) newDef(name, repo, dir, by string, central bool) FloorDef {
	taken, used := map[string]bool{}, map[int]bool{}
	for _, d := range append(slices.Clone(b.defs), b.pendingLocked()...) {
		taken[d.ID], used[d.Palette] = true, true
	}
	base := strings.Trim(notIDChars.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(base) > 32 {
		base = base[:32]
	}
	if base == "" {
		base = "floor"
	}
	id := base
	for n := 2; taken[id]; n++ {
		id = base + "-" + itoa(n)
	}
	// The first look nobody has, so floors side by side never match; then round again.
	palette := (len(b.defs) + len(b.cloning)) % shared.FloorPalettes
	for i := range shared.FloorPalettes {
		if !used[i] {
			palette = i
			break
		}
	}
	def := FloorDef{ID: id, Name: name, Repo: repo, Dir: dir, Palette: palette, AddedBy: by, AddedAt: nowMs()}
	if central {
		def.Data = newFloorData(b.dataDir, id, dir)
	}
	return def
}

var (
	githubPrefix = regexp.MustCompile(`(?i)^(?:https?://|ssh://)?(?:[\w.-]+@)?github\.com[/:]`)
	repoOwner    = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)
	repoName     = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)
	queryTail    = regexp.MustCompile(`[?#].*$`)
	slashesTail  = regexp.MustCompile(`/+$`)
	dotGit       = regexp.MustCompile(`(?i)\.git$`)
	onGitHub     = regexp.MustCompile(`(?i)github\.com[/:]`)
)

// normalizeRepo is owner/name from anything naming a GitHub repository, or "" (src/shared/floors.ts).
func normalizeRepo(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	s = jsTrim(s)
	if len(utf16Units(s)) > 200 {
		return ""
	}
	s = githubPrefix.ReplaceAllString(s, "")
	s = dotGit.ReplaceAllString(slashesTail.ReplaceAllString(queryTail.ReplaceAllString(s, ""), ""), "")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || !repoOwner.MatchString(parts[0]) || !repoName.MatchString(parts[1]) || parts[1] == "." || parts[1] == ".." {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

// originRepo is the GitHub repository a checkout's origin is, if it's one.
func originRepo(dir string) string {
	url := git(dir, "remote", "get-url", "origin")
	if url == nil || !onGitHub.MatchString(*url) {
		return ""
	}
	return normalizeRepo(*url)
}

// git runs git in dir: its output, trimmed, or nil when it fails.
func git(dir string, args ...string) *string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	s := jsTrim(string(out))
	return &s
}

// tildify writes a path under the home folder as ~/….
func tildify(p string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == home || strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

func nowMs() float64 { return float64(time.Now().UnixMilli()) }

// setProjectsDir clones new floors into raw from now on ("~" is the home folder; "" goes back to
// the default). It says why it can't, if it can't.
func (b *Building) setProjectsDir(raw, by string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := jsTrim(raw)
	dir := b.defaultProjectsDir
	if text != "" {
		typed := untildify(text)
		if !filepath.IsAbs(typed) {
			return "Use a full path, like ~/Workspace"
		}
		dir = filepath.Clean(typed)
	}
	if dir != b.defaultProjectsDir {
		if why := unwritable(dir); why != "" {
			return why
		}
		// Cloning into a project would nest checkouts inside its git tree.
		for _, d := range b.defs {
			if within(dir, filepath.Clean(d.Dir)) {
				return tildify(dir) + " is inside " + d.Name + "'s checkout — pick a folder outside every project"
			}
		}
	}
	if dir == b.defaultProjectsDir {
		b.picked = nil
	} else {
		b.picked = &picked{Dir: dir, By: by, At: nowMs()}
	}
	var save any = struct{}{}
	if b.picked != nil {
		save = b.picked
	}
	if err := writeJSON(b.pickedFile, save); err != nil {
		log.Printf("agent-office: couldn't save the projects folder: %v", err)
	}
	return ""
}

func untildify(p string) string {
	home, err := os.UserHomeDir()
	if err == nil && (p == "~" || strings.HasPrefix(p, "~/")) {
		return filepath.Join(home, p[1:])
	}
	return p
}

// within says whether dir is parent or somewhere under it.
func within(dir, parent string) bool {
	rel, err := filepath.Rel(parent, dir)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

// unwritable is why the office couldn't make checkouts under dir, if it couldn't. It's made on the
// first clone, so it needn't exist yet.
func unwritable(dir string) string {
	at := dir
	for {
		if _, err := os.Stat(at); err == nil || filepath.Dir(at) == at {
			break
		}
		at = filepath.Dir(at)
	}
	st, err := os.Stat(at)
	if err != nil {
		return "The office can't write in " + tildify(at)
	}
	if !st.IsDir() {
		return tildify(at) + " isn't a folder"
	}
	f, err := os.CreateTemp(at, ".agent-office-check-*")
	if err != nil {
		return "The office can't write in " + tildify(at)
	}
	f.Close()
	os.Remove(f.Name())
	return ""
}
