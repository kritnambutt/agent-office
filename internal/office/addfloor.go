package office

// Adding floors to the building and taking them off (floordata.ts): a
// repository cloned with the office machine's gh login into <projects>/<owner>/<repo>, or a checkout
// already on the machine, used as it is. A floor added since the office kept its data together keeps
// it in the office's folder, at .agent-office/floors/<floor>/, so its project stays as it was.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kritnambutt/hive-deck/internal/clone"
	"github.com/kritnambutt/hive-deck/internal/protocol"
)

// maxFloors is the most floors the building has (MAX_FLOORS).
const maxFloors = 16

// reposTTL is how long the list of repositories gh can see is reused before it's asked again.
const reposTTL = 5 * time.Minute

// maxRepos is the most repositories a list holds.
const maxRepos = 1000

// pendingFloor is a floor on its way: its clone, and who can stop it besides admins.
type pendingFloor struct {
	key string
	def FloorDef
	run *clone.Run
	// owner is the account that added it.
	owner string
	// empty: GitHub says the repository has no commits yet, so there's nothing to check out.
	empty bool
}

// savedClone is a clone under way, as cloning.json keeps it for the next office to pick up.
type savedClone struct {
	FloorDef
	Pid   int    `json:"pid"`
	Log   string `json:"log"`
	Owner string `json:"owner,omitzero"`
	Empty bool   `json:"empty"`
}

type repoCache struct {
	at    time.Time
	done  chan struct{}
	repos []protocol.RepoChoice
	err   error
}

var localPath = regexp.MustCompile(`^(?:~(?:[\\/]|$)|/|[a-zA-Z]:[\\/]|\\\\)`)

// isLocalPath says whether what someone typed is a folder on the office's machine, not a repository.
func isLocalPath(s string) bool { return localPath.MatchString(jsTrim(s)) }

func sameRepo(a, b string) bool { return a != "" && b != "" && strings.EqualFold(a, b) }

// pendingLocked is the floors on their way; b.mu is held.
func (b *Building) pendingLocked() []FloorDef {
	out := make([]FloorDef, 0, len(b.cloning))
	for _, p := range b.cloning {
		out = append(out, p.def)
	}
	return out
}

// pending is the floors on their way: shown in the elevator, but nobody can ride there yet.
func (b *Building) pending() []FloorDef {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingLocked()
}

func (b *Building) pendingFloor(id string) *pendingFloor {
	for _, p := range b.cloning {
		if p.def.ID == id {
			return p
		}
	}
	return nil
}

func (b *Building) cloningRepo(repo string) bool {
	return slices.ContainsFunc(b.cloning, func(p *pendingFloor) bool { return p.key == strings.ToLower(repo) })
}

func (b *Building) hasRepo(repo string) bool {
	return slices.ContainsFunc(b.defs, func(d FloorDef) bool { return sameRepo(d.Repo, repo) })
}

func (b *Building) dropPending(p *pendingFloor) {
	b.cloning = slices.DeleteFunc(b.cloning, func(q *pendingFloor) bool { return q == p })
}

// cloneProgress is how a floor on its way is getting on, once git says.
func (b *Building) cloneProgress(id string) *protocol.CloneProgress {
	b.mu.Lock()
	p := b.pendingFloor(id)
	b.mu.Unlock()
	if p == nil || p.run == nil {
		return nil
	}
	return p.run.Progress()
}

// watchClones has fn hear whenever a clone gets further along (at most once a second each).
func (b *Building) watchClones(fn func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cloneChanged = fn
}

func (b *Building) cloneOptions() clone.Options {
	return clone.Options{Changed: func() {
		b.mu.Lock()
		fn := b.cloneChanged
		b.mu.Unlock()
		if fn != nil {
			fn()
		}
	}}
}

// cancel stops a floor's clone before it's there, if may lets whoever's asking stop one owner added.
// git tidies away what it had cloned, and add returns why. It says why it can't, if it can't.
func (b *Building) cancel(id, why string, may func(owner string) bool) string {
	b.mu.Lock()
	p := b.pendingFloor(id)
	if p == nil {
		defer b.mu.Unlock()
		if slices.ContainsFunc(b.defs, func(d FloorDef) bool { return d.ID == id }) {
			return "That floor is already there"
		}
		return "No such floor"
	}
	run := p.run
	b.mu.Unlock()
	if !may(p.owner) {
		return "Only admins, or whoever added it, can stop a floor on its way"
	}
	if run == nil {
		return "There's no clone to stop yet — try again in a moment"
	}
	run.Stop(why)
	return ""
}

// resumeClones picks up the clones an office before this one left running (it restarted
// mid-clone): each goes on as a floor on its way, and done hears how it ended, with nothing locked.
// One that finished with no office watching becomes its floor now.
func (b *Building) resumeClones(done func(def FloorDef, err string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.loadClones() {
		repo := normalizeRepo(s.Repo)
		if repo == "" || b.hasRepo(repo) || b.cloningRepo(repo) {
			clone.DropLog(s.Log)
			continue
		}
		def := b.newDef(s.Name, repo, s.Dir, s.AddedBy, true)
		p := &pendingFloor{key: strings.ToLower(repo), def: def, owner: s.Owner, empty: s.Empty}
		run := clone.Adopt(s.Pid, s.Log, b.cloneOptions())
		if run == nil {
			clone.DropLog(s.Log)
			if checkoutAt(def.Dir, repo, p.empty) != "ok" {
				go done(FloorDef{}, "Cloning "+repo+" stopped when the office restarted — add it again")
				continue
			}
			b.defs = append(b.defs, def)
			b.save()
			go done(def, "")
			continue
		}
		p.run = run
		b.cloning = append(b.cloning, p)
		go func() {
			end := run.Wait()
			err := b.settle(p, end)
			b.mu.Lock()
			b.dropPending(p)
			b.saveClones()
			if err == "" {
				b.defs = append(b.defs, def)
				b.save()
			}
			b.mu.Unlock()
			done(def, err)
		}()
	}
	b.saveClones()
}

// shutdown: the office is closing. Its clones stop, or with keep (a restart) carry on for the next
// office to pick up.
func (b *Building) shutdown(keep bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range b.cloning {
		if p.run == nil {
			continue
		}
		if keep {
			p.run.Release()
		} else {
			p.run.Stop("The office closed before the clone finished")
		}
	}
	if keep {
		return
	}
	b.cloning = nil
	b.saveClones()
}

// remove takes a floor off the building. Its checkout stays where it is, with its workers, queue and
// pictures in its data folder: adding the repository again moves back in. It returns the floor, or
// why it can't.
func (b *Building) remove(id, by string) (FloorDef, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.defs, func(d FloorDef) bool { return d.ID == id })
	if i < 0 {
		if b.pendingFloor(id) != nil {
			return FloorDef{}, "That floor is still being cloned — stop it, or take it off once it's there"
		}
		return FloorDef{}, "No such floor"
	}
	def := b.defs[i]
	b.defs = slices.Delete(b.defs, i, i+1)
	if id == b.localID {
		b.localID = ""
		b.setLocalOff(&picked{Dir: def.Dir, By: by, At: nowMs()})
	}
	b.save()
	return def, ""
}

// add clones a repository into the projects folder and adds it as a floor, or makes a folder on the
// office's machine one. started hears about the floor as soon as the clone begins (with nothing
// locked); add returns the finished floor, or why there's none. A checkout that's already where the
// clone would go is used as it is. account (whoever's adding it) can stop the clone, as admins can.
func (b *Building) add(input, by string, started func(FloorDef), account string) (FloorDef, string) {
	if isLocalPath(input) {
		return b.addLocal(input, by, started)
	}
	wanted := normalizeRepo(input)
	if wanted == "" {
		return FloorDef{}, "Pick a repository, or type it as owner/name"
	}
	b.mu.Lock()
	if why := b.refuse(wanted); why != "" {
		b.mu.Unlock()
		return FloorDef{}, why
	}
	// The office's own checkout, taken off before: it moves back in where it is, not into a second clone.
	if home := b.local; b.localOff != nil && home != nil && sameRepo(home.repo, wanted) && exists(home.dir) {
		def := b.newDef(filepath.Base(home.dir), home.repo, home.dir, by, false)
		b.defs = append(b.defs, def)
		b.localID = def.ID
		b.setLocalOff(nil)
		b.save()
		b.mu.Unlock()
		started(def)
		return def, ""
	}
	b.mu.Unlock()
	// Asking GitHub first says whether this login can see it at all, and gets the name's real case.
	out, err := b.gh([]string{"repo", "view", wanted, "--json", "nameWithOwner,isEmpty"}, b.dataDir, 30*time.Second, nil)
	if err != nil {
		return FloorDef{}, "Couldn't find " + wanted + " on GitHub: " + err.Error()
	}
	var view struct {
		NameWithOwner any  `json:"nameWithOwner"`
		IsEmpty       bool `json:"isEmpty"`
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		return FloorDef{}, "Couldn't find " + wanted + " on GitHub: " + err.Error()
	}
	repo := normalizeRepo(view.NameWithOwner)
	if repo == "" {
		repo = wanted
	}
	b.mu.Lock()
	if b.hasRepo(repo) {
		b.mu.Unlock()
		return FloorDef{}, repo + " already has a floor"
	}
	if b.cloningRepo(repo) {
		b.mu.Unlock()
		return FloorDef{}, repo + " is already being cloned"
	}
	owner, name, _ := strings.Cut(repo, "/")
	dest := filepath.Join(b.projectsDir(), owner, name)
	for _, d := range b.defs {
		if abs, _ := filepath.Abs(d.Dir); abs == dest {
			b.mu.Unlock()
			return FloorDef{}, dest + " is already a floor"
		}
	}
	def := b.newDef(name, repo, dest, by, true)
	p := &pendingFloor{key: strings.ToLower(repo), def: def, owner: account, empty: view.IsEmpty}
	b.cloning = append(b.cloning, p)
	b.mu.Unlock()
	started(def)
	why := b.cloneInto(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dropPending(p)
	b.saveClones()
	if why != "" {
		return FloorDef{}, why
	}
	b.defs = append(b.defs, def)
	b.save()
	return def, ""
}

// refuse is why wanted can't have a floor now, if it can't; b.mu is held.
func (b *Building) refuse(wanted string) string {
	switch {
	case b.hasRepo(wanted):
		return wanted + " already has a floor"
	case b.cloningRepo(wanted):
		return wanted + " is already being cloned"
	case len(b.defs)+len(b.cloning) >= maxFloors:
		return fmt.Sprintf("The building is full (%d floors)", maxFloors)
	}
	return ""
}

// addLocal makes the folder someone typed or picked (~/code/app) a floor, as it is, git checkout or
// not: nothing is cloned.
func (b *Building) addLocal(typed, by string, started func(FloorDef)) (FloorDef, string) {
	dir, err := localCheckoutDir(typed, "")
	if err != nil {
		return FloorDef{}, err.Error()
	}
	repo := originRepo(dir)
	b.mu.Lock()
	for _, d := range b.defs {
		at, _ := filepath.Abs(d.Dir)
		if within(dir, at) || within(at, dir) {
			b.mu.Unlock()
			if at == dir {
				return FloorDef{}, fmt.Sprintf("%s is already a floor (%s)", tildify(dir), d.Name)
			}
			return FloorDef{}, fmt.Sprintf("%s overlaps %s's checkout", tildify(dir), d.Name)
		}
	}
	if repo != "" && b.hasRepo(repo) {
		b.mu.Unlock()
		return FloorDef{}, repo + " already has a floor"
	}
	if len(b.defs)+len(b.cloning) >= maxFloors {
		b.mu.Unlock()
		return FloorDef{}, fmt.Sprintf("The building is full (%d floors)", maxFloors)
	}
	def := b.newDef(filepath.Base(dir), repo, dir, by, true)
	b.defs = append(b.defs, def)
	b.save()
	b.mu.Unlock()
	started(def)
	return def, ""
}

// cloneInto clones a floor on its way, or checks that what's already there is its repository. It
// says what went wrong, if anything.
func (b *Building) cloneInto(p *pendingFloor) string {
	dest, repo := p.def.Dir, p.def.Repo
	switch there := checkoutAt(dest, repo, p.empty); there {
	case "ok":
		// Cloned before (a floor that was taken off the list, or by hand): move back in.
		return ""
	case "none":
	default:
		return there
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Sprintf("Couldn't make %s: %v", filepath.Dir(dest), err)
	}
	if b.terminal {
		return cloneHere(repo, dest)
	}
	if err := os.MkdirAll(b.logsDir, 0o700); err != nil {
		return fmt.Sprintf("Couldn't make %s: %v", b.logsDir, err)
	}
	run, why := clone.Start(repo, dest, filepath.Join(b.logsDir, strings.Replace(repo, "/", "__", 1)+".log"), b.cloneOptions())
	if why != "" {
		return why
	}
	b.mu.Lock()
	p.run = run
	b.saveClones()
	b.mu.Unlock()
	return b.settle(p, run.Wait())
}

// settle says whether a clone that ended left its checkout: what went wrong if it didn't.
func (b *Building) settle(p *pendingFloor, end clone.End) string {
	if p.run != nil {
		clone.DropLog(p.run.Log)
	}
	if end.Stopped != "" {
		return end.Stopped
	}
	// Its exit code isn't the word on it (a clone an office before this one started has none): the checkout is.
	if checkoutAt(p.def.Dir, p.def.Repo, p.empty) == "ok" {
		return ""
	}
	return "Couldn't clone " + p.def.Repo + ": " + clone.WhyFailed(end.Output)
}

// repoChoices is the repositories the office's gh login can clone, most recently pushed first.
// Blocking: it asks gh, unless it did in the last five minutes.
func (b *Building) repoChoices(refresh bool) ([]protocol.RepoChoice, error) {
	b.mu.Lock()
	c := b.repos
	if c == nil || refresh || time.Since(c.at) >= reposTTL {
		c = &repoCache{at: time.Now(), done: make(chan struct{})}
		b.repos = c
		b.mu.Unlock()
		c.repos, c.err = b.listRepos()
		close(c.done)
		if c.err != nil {
			// A failure is worth asking again next time, not keeping for five minutes.
			b.mu.Lock()
			if b.repos == c {
				b.repos = nil
			}
			b.mu.Unlock()
		}
		return c.repos, c.err
	}
	b.mu.Unlock()
	<-c.done
	return c.repos, c.err
}

func (b *Building) listRepos() ([]protocol.RepoChoice, error) {
	out, err := b.gh([]string{
		"api", "--paginate", "user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member",
		"--jq", `.[] | {name: .full_name, description: (.description // ""), private: .private, pushedAt: .pushed_at}`,
	}, b.dataDir, 90*time.Second, nil)
	if err != nil {
		return nil, err
	}
	repos := []protocol.RepoChoice{}
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if jsTrim(line) == "" {
			continue
		}
		var r struct {
			Name        any `json:"name"`
			Description any `json:"description"`
			Private     any `json:"private"`
			PushedAt    any `json:"pushedAt"`
		}
		if json.Unmarshal([]byte(line), &r) == nil {
			name := normalizeRepo(r.Name)
			if name == "" || seen[strings.ToLower(name)] {
				continue
			}
			seen[strings.ToLower(name)] = true
			c := protocol.RepoChoice{Name: name, Private: r.Private == true}
			if d, _ := r.Description.(string); d != "" {
				d = jsSliceUnits(d, 200)
				c.Description = &d
			}
			if at, ok := r.PushedAt.(string); ok {
				c.PushedAt = &at
			}
			repos = append(repos, c)
		}
		if len(repos) >= maxRepos {
			break
		}
	}
	at := func(c protocol.RepoChoice) string {
		if c.PushedAt == nil {
			return ""
		}
		return *c.PushedAt
	}
	sort.SliceStable(repos, func(i, j int) bool { return at(repos[i]) > at(repos[j]) })
	return repos, nil
}

func (b *Building) loadClones() []savedClone {
	raw, err := os.ReadFile(b.clonesFile)
	if err != nil {
		return nil
	}
	var saved []savedClone
	if json.Unmarshal(raw, &saved) != nil {
		return nil
	}
	// Its log is one of ours (it gets deleted), in .agent-office/clones.
	return slices.DeleteFunc(saved, func(s savedClone) bool {
		return s.Pid <= 0 || filepath.Dir(s.Log) != b.logsDir || !filepath.IsAbs(s.Dir) || s.Name == ""
	})
}

// saveClones keeps the clones under way in cloning.json, so the next office can pick them up after a
// restart; b.mu is held.
func (b *Building) saveClones() {
	var saved []savedClone
	for _, p := range b.cloning {
		if p.run != nil {
			saved = append(saved, savedClone{FloorDef: p.def, Pid: p.run.Pid, Log: p.run.Log, Owner: p.owner, Empty: p.empty})
		}
	}
	if len(saved) == 0 {
		if err := os.Remove(b.clonesFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("agent-office: couldn't save %s: %v", b.clonesFile, err)
		}
		return
	}
	if err := writeJSON(b.clonesFile, saved); err != nil {
		log.Printf("agent-office: couldn't save %s: %v", b.clonesFile, err)
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// checkoutAt is what's at dest: nothing yet ("none"), a checkout of repo ("ok"), or why it's in the
// way. A clone that was cut off has its origin but no commit checked out; an empty repository has none to.
func checkoutAt(dest, repo string, empty bool) string {
	st, err := os.Stat(dest)
	if err != nil {
		return "none"
	}
	if !st.IsDir() {
		return dest + " is already there and isn't a folder"
	}
	if names, _ := os.ReadDir(dest); len(names) == 0 {
		return "none"
	}
	if !sameRepo(originRepo(dest), repo) {
		return dest + " already exists and isn't a checkout of " + repo + " — move it out of the way first"
	}
	if !empty && git(dest, "rev-parse", "--verify", "--quiet", "HEAD^{commit}") == nil {
		return dest + " is a clone of " + repo + " that didn't finish — delete that folder and add the floor again"
	}
	return "ok"
}

// floorMark is what a floor's data folder says about whose it is, so adding that checkout again moves back in.
const floorMark = "floor.json"

// newFloorData is the data folder for a new floor of the checkout at dir: the one it had before, if
// it was a floor already (in the office's folder, or in its own .agent-office, which it keeps: ""),
// else a new one named after the floor (id), with -2, -3… when another checkout has that name.
func newFloorData(officeData, id, dir string) string {
	if exists(filepath.Join(dir, ".agent-office")) {
		return ""
	}
	root := filepath.Join(officeData, "floors")
	var names []string
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			names = append(names, e.Name())
		}
	}
	for _, n := range names {
		raw, err := os.ReadFile(filepath.Join(root, n, floorMark))
		var mark struct {
			Dir any `json:"dir"`
		}
		if err == nil && json.Unmarshal(raw, &mark) == nil && mark.Dir == dir {
			return filepath.Join(root, n)
		}
	}
	name := id
	for n := 2; slices.Contains(names, name); n++ {
		name = id + "-" + itoa(n)
	}
	return filepath.Join(root, name)
}

var tildeSlash = regexp.MustCompile(`^~[\\/]`)

// localCheckoutDir is the project folder someone typed or picked (~/code/app), as an absolute path,
// or why it can't be a floor. Any folder will do: the top of a git checkout gives each worker a
// worktree of it, and a folder without git is used as it is. A folder inside a checkout isn't one,
// since its workers' worktrees would be of the whole checkout. home "" is the home folder.
func localCheckoutDir(typed, home string) (string, error) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	t := jsTrim(typed)
	if t == "~" || tildeSlash.MatchString(t) {
		t = filepath.Join(home, t[1:])
	}
	dir, _ := filepath.Abs(t)
	st, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("There's no folder at %s", dir)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", dir)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if h, _ := filepath.EvalSymlinks(home); real == h || filepath.Dir(real) == real {
		return "", fmt.Errorf("%s holds everything else: pick a project's own folder", dir)
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		// Not in a git checkout: a plain folder, which workers work in as it is.
		return dir, nil
	}
	top := strings.TrimSpace(string(out))
	if abs, _ := filepath.Abs(top); abs != real {
		return "", fmt.Errorf("%s is inside the checkout at %s — add that folder instead", dir, top)
	}
	return dir, nil
}
