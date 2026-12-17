package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/custom"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// MaxVersions is how many versions of one skill are kept; the oldest old ones go first.
const MaxVersions = 20

var skillName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ErrNoSkill is a skill that isn't there to revise.
var ErrNoSkill = errors.New("no such skill")

// Skills are the skills of one scope (the machine's or a floor's): their live SKILL.md in
// <data>/custom/skills/<name>/ and the versions the office kept in <data>/learn/skills/<name>/.
type Skills struct {
	Data string
	// Builtins: the office's own skills count as this scope's (the machine's), revised into it.
	Builtins bool
	Now      func() time.Time
}

var locks sync.Map // a skill's versions folder → *sync.Mutex

func (s Skills) lock(name string) func() {
	m, _ := locks.LoadOrStore(s.versionsDir(name), &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

func (s Skills) liveDir(name string) string { return filepath.Join(custom.Dir(s.Data), "skills", name) }
func (s Skills) versionsDir(name string) string {
	return filepath.Join(s.Data, "learn", "skills", name)
}
func (s Skills) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Live is a skill's SKILL.md as workers get it from this scope, and where it's from.
func (s Skills) Live(name string) (text, from string, err error) {
	if !skillName.MatchString(name) {
		return "", "", ErrNoSkill
	}
	if b, err := os.ReadFile(filepath.Join(s.liveDir(name), "SKILL.md")); err == nil {
		return string(b), s.own(), nil
	}
	if s.Builtins {
		if b, err := fs.ReadFile(custom.Builtin, path.Join("skills", name, "SKILL.md")); err == nil {
			return string(b), "built-in", nil
		}
	}
	return "", "", ErrNoSkill
}

// own is what this scope's own skills are: the machine's or a floor's.
func (s Skills) own() string {
	if s.Builtins {
		return "machine"
	}
	return "floor"
}

// Versions are a skill's kept versions, the newest first.
func (s Skills) Versions(name string) []protocol.SkillVersion {
	var out []protocol.SkillVersion
	if b, err := os.ReadFile(filepath.Join(s.versionsDir(name), "versions.json")); err == nil {
		json.Unmarshal(b, &out)
	}
	slices.SortFunc(out, func(a, b protocol.SkillVersion) int { return int(b.N - a.N) })
	if out == nil {
		out = []protocol.SkillVersion{}
	}
	return out
}

func (s Skills) save(name string, vs []protocol.SkillVersion) error {
	b, err := json.MarshalIndent(vs, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.versionsDir(name), "versions.json"), b)
}

// Text is version n of a skill.
func (s Skills) Text(name string, n int) (string, error) {
	b, err := os.ReadFile(filepath.Join(s.versionsDir(name), strconv.Itoa(n)+".md"))
	return string(b), err
}

// Propose keeps text as the skill's next version, not live: a candidate. The live text becomes
// version 1 first when nothing was kept yet, so it can always be gone back to.
func (s Skills) Propose(name, text, by, note string) (int, error) {
	defer s.lock(name)()
	live, _, err := s.Live(name)
	if err != nil {
		return 0, err
	}
	vs := s.Versions(name)
	if len(vs) == 0 {
		if err := writeFile(filepath.Join(s.versionsDir(name), "1.md"), []byte(live)); err != nil {
			return 0, err
		}
		vs = []protocol.SkillVersion{{N: 1, At: float64(s.now().UnixMilli()), By: "the office", Note: "As it was before the first rewrite", Status: "live"}}
	}
	n := int(vs[0].N) + 1
	if err := writeFile(filepath.Join(s.versionsDir(name), strconv.Itoa(n)+".md"), []byte(text)); err != nil {
		return 0, err
	}
	vs = append([]protocol.SkillVersion{{N: float64(n), At: float64(s.now().UnixMilli()), By: by, Note: note, Status: "candidate"}}, vs...)
	return n, s.save(name, s.prune(name, vs))
}

// prune drops the oldest old versions past MaxVersions.
func (s Skills) prune(name string, vs []protocol.SkillVersion) []protocol.SkillVersion {
	for len(vs) > MaxVersions {
		at := -1
		for i := len(vs) - 1; i >= 0; i-- {
			if vs[i].Status == "old" {
				at = i
				break
			}
		}
		if at < 0 {
			break
		}
		os.Remove(filepath.Join(s.versionsDir(name), strconv.Itoa(int(vs[at].N))+".md"))
		vs = slices.Delete(vs, at, at+1)
	}
	return vs
}

// Use makes version n live (status "live", or "trial" to be kept or undone); what was live before
// is old, and a trial that's left goes back to being a candidate.
func (s Skills) Use(name string, n int, status string) error {
	if status != "live" && status != "trial" {
		return fmt.Errorf("status %q", status)
	}
	defer s.lock(name)()
	vs := s.Versions(name)
	at := slices.IndexFunc(vs, func(v protocol.SkillVersion) bool { return int(v.N) == n })
	if at < 0 {
		return fmt.Errorf("no version %d of %s", n, name)
	}
	text, err := s.Text(name, n)
	if err != nil {
		return err
	}
	if err := s.putLive(name, text); err != nil {
		return err
	}
	for i := range vs {
		switch {
		case i == at:
			vs[i].Status = status
		case vs[i].Status == "live":
			vs[i].Status = "old"
		case vs[i].Status == "trial":
			vs[i].Status = "candidate"
		}
	}
	return s.save(name, vs)
}

// SetEval keeps how version n was judged.
func (s Skills) SetEval(name string, n int, e protocol.LearnEval) error {
	defer s.lock(name)()
	vs := s.Versions(name)
	for i := range vs {
		if int(vs[i].N) == n {
			vs[i].Eval = &e
			return s.save(name, vs)
		}
	}
	return fmt.Errorf("no version %d of %s", n, name)
}

// putLive writes text as the skill's live SKILL.md. A built-in skill is copied into this scope
// first, with its other files, so the rewrite takes its place.
func (s Skills) putLive(name, text string) error {
	dir := s.liveDir(name)
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil && s.Builtins {
		root := path.Join("skills", name)
		fs.WalkDir(custom.Builtin, root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || path.Base(p) == "SKILL.md" {
				return nil
			}
			if b, err := fs.ReadFile(custom.Builtin, p); err == nil {
				writeFile(filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(p, root+"/"))), b)
			}
			return nil
		})
	}
	return writeFile(filepath.Join(dir, "SKILL.md"), []byte(text))
}

// List is every skill this scope can revise, with its versions.
func (s Skills) List() []protocol.LearnSkill {
	seen := map[string]protocol.LearnSkill{}
	add := func(set []protocol.CustomSkillInfo, from string) {
		for _, k := range set {
			seen[k.Name] = protocol.LearnSkill{Name: k.Name, Description: k.Description, From: from}
		}
	}
	if s.Builtins {
		add(custom.Builtins(), "built-in")
	}
	add(custom.Scope(custom.Dir(s.Data)).Skills, s.own())
	out := make([]protocol.LearnSkill, 0, len(seen))
	for _, k := range seen {
		k.Versions = s.Versions(k.Name)
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b protocol.LearnSkill) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func writeFile(file string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}
