package office

// One floor of the building: a project's checkout. Its workers, boards, queue
// and the rest of what a floor keeps come in later parts of the port; until then a floor shows what
// a new one has (see later.go).

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kritnambutt/hive-deck/internal/changes"
	"github.com/kritnambutt/hive-deck/internal/config"
	"github.com/kritnambutt/hive-deck/internal/docs"
	"github.com/kritnambutt/hive-deck/internal/dog"
	"github.com/kritnambutt/hive-deck/internal/github"
	"github.com/kritnambutt/hive-deck/internal/meetings"
	"github.com/kritnambutt/hive-deck/internal/project"
	"github.com/kritnambutt/hive-deck/internal/protocol"
	"github.com/kritnambutt/hive-deck/internal/providers"
	"github.com/kritnambutt/hive-deck/internal/queue"
	"github.com/kritnambutt/hive-deck/internal/serial"
	"github.com/kritnambutt/hive-deck/internal/shared"
	"github.com/kritnambutt/hive-deck/internal/toys"
	"github.com/kritnambutt/hive-deck/internal/workers"
)

// Floor is one floor of the building.
type Floor struct {
	def     FloorDef
	id, dir string
	project protocol.ProjectInfo
	workers *workers.Manager
	queue   *queue.Queue
	runs    *project.Project
	// The GitHub boards (github.go).
	github     *github.GitHub
	merges     *github.MergeWatch
	boardsStop chan struct{}
	// colours are what its plugins and the machine's paint over its palette (custom.go).
	colours *protocol.FloorColours
	// What each worker changed, for the Changes window at its desk (changes.go).
	changes    *changes.Changes
	changesOut *serial.Queue
	// A look for workers whose work landed, due shortly (landing.go); o.mu guards it.
	landedTimer *time.Timer
	// The signs over its desks, and how far its back office is built out (floorplan.go).
	plan *floorPlan
	// The meeting room (meetings.go).
	meetings *meetings.Room
	// The ball, the cars and the jukebox (toys.go).
	toys floorToys
	// The whiteboard (whiteboard.go); it has a lock of its own.
	whiteboard *toys.Whiteboard
	// The bookshelf: the project's Markdown files (files.go).
	docs *docs.Docs
	// The dog (dog.go).
	dog *dog.Dog
}

// openFloor opens a floor of the building, or says in the log why it can't.
func (o *Office) openFloor(def FloorDef) *Floor {
	if _, err := os.Stat(def.Dir); err != nil {
		log.Printf("agent-office: the %s floor's checkout is gone (%s) — it stays closed until it's back", def.Name, def.Dir)
		return nil
	}
	data := def.dataDir()
	// Kept in the office's folder, the project has nothing of the office's in it to keep out of git.
	if def.Data != "" {
		if err := makeFloorData(data, def.Dir, def.Repo); err != nil {
			log.Printf("agent-office: couldn't open the %s floor: %v", def.Name, err)
			return nil
		}
	} else {
		if err := os.MkdirAll(data, 0o700); err != nil {
			log.Printf("agent-office: couldn't open the %s floor: %v", def.Name, err)
			return nil
		}
		config.ExcludeFromGit(def.Dir, ".agent-office/")
	}
	f := &Floor{def: def, id: def.ID, dir: def.Dir, project: projectInfo(def.Dir, def.Name, o.cfg.AgentCmd, o.cfg.AgentArgs), plan: openFloorPlan(data)}
	o.openDog(f, data)
	o.paintFromPlugins(f)
	o.openWorkers(f)
	o.openGitHub(f)
	o.openChanges(f)
	o.openMeetings(f)
	openToys(f)
	f.whiteboard = toys.OpenWhiteboard(data)
	f.docs = docs.New(def.Dir)
	o.floors = append(o.floors, f)
	return f
}

// makeFloorData makes a floor's data folder in the office's, marked with the checkout it's for.
func makeFloorData(data, dir, repo string) error {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	mark := filepath.Join(data, "floor.json")
	if _, err := os.Stat(mark); err == nil {
		return nil
	}
	return writeJSONLine(mark, struct {
		Dir  string `json:"dir"`
		Repo string `json:"repo,omitzero"`
	}{dir, repo})
}

// info is the floor as the elevator shows it.
func (f *Floor) info(people int, local bool) protocol.FloorInfo {
	i := protocol.FloorInfo{
		Id: f.id, Name: f.def.Name, Dir: f.dir, Branch: f.project.Branch,
		Palette: float64(f.def.Palette), AddedBy: f.def.AddedBy, AddedAt: f.def.AddedAt,
		People: float64(people), Wing: float64(f.plan.wing()), Colours: f.colours,
	}
	for _, w := range f.workers.List() {
		if seat, _ := workers.SeatByID(w.DeskId); seat.Station != "" {
			continue // the board agents at their kiosks aren't counted
		}
		i.Workers++
		if w.Status == "working" {
			i.Busy++
		}
		if w.Kind == "agent" && (w.Status == "needs_input" || w.Status == "done" && !w.Acked) {
			i.Waiting++
		}
	}
	if f.def.Repo != "" {
		i.Repo = &f.def.Repo
	}
	if local {
		yes := true
		i.Local = &yes
	}
	if f.def.Scratch {
		yes := true
		i.Scratch = &yes
	}
	return i
}

// projectInfo is what git says about a checkout: its name, branch and origin for the top bar.
func projectInfo(dir, name, agentCmd string, agentArgs []string) protocol.ProjectInfo {
	configured := configuredProvider(agentCmd)
	p := protocol.ProjectInfo{
		Name: name, Dir: dir,
		Branch: git(dir, "rev-parse", "--abbrev-ref", "HEAD"), Remote: git(dir, "remote", "get-url", "origin"),
		AgentCmd:        strings.Join(append([]string{agentCmd}, agentArgs...), " "),
		DefaultProvider: protocol.AgentProvider(configured),
	}
	for _, a := range agentProviders(configured) {
		p.AgentProviders = append(p.AgentProviders, protocol.AgentProvider(a))
	}
	return p
}

// configuredProvider is the provider an --agent command runs, by its executable's name.
func configuredProvider(command string) string { return providers.Configured(command) }

// agentProviders are the providers an office started with configured can hire: the ones it knows,
// and a custom --agent only when that's what it was started with.
func agentProviders(configured string) []string {
	return slices.DeleteFunc(slices.Clone(shared.AgentProviders), func(p string) bool { return p == "custom" && configured != "custom" })
}
