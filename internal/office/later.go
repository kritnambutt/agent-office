package office

// What the Go office sends for the parts of the office it hasn't ported yet: each as a new office,
// or a new floor, has it. Each comes out of here as its part is ported, in the order of the port's
// plan (docs/go-port.md): workers and the queue with the workers, usage and limits with the event
// log, the settings in one place, GitHub, invites, the tunnel and upgrades with the accounts and
// GitHub part, and the 3D office's own things (the dog, the cars, the jukebox…) last.

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// officeLater is the building-wide parts of the welcome that aren't ported yet.
type officeLater struct {
	Invites      bool                       `json:"invites"`
	Upgrade      protocol.UpgradeState      `json:"upgrade"`
	Usage        protocol.UsageState        `json:"usage"`
	Limits       protocol.PlanLimits        `json:"limits"`
	Notify       protocol.NotifyState       `json:"notify"`
	Machine      protocol.MachineState      `json:"machine"`
	Sky          protocol.SkyState          `json:"sky"`
	Theme        protocol.ThemeState        `json:"theme"`
	Map          protocol.MapState          `json:"map"`
	Prompts      protocol.PromptsState      `json:"prompts"`
	LeaveOnMerge protocol.LeaveOnMergeState `json:"leaveOnMerge"`
}

func (o *Office) officeLater() officeLater {
	now := time.Now()
	_, offset := now.Zone()
	utcOffset := float64(offset / 60)
	zero := protocol.Usage{}
	usage := protocol.UsageState{Total: zero, Today: zero, Day: now.Format("2006-01-02"), PauseHiring: o.cfg.BudgetPause}
	if o.cfg.Budget > 0 {
		usage.Budget = &o.cfg.Budget
	}
	return officeLater{
		Invites:      o.cfg.Tailnet != "",
		Upgrade:      protocol.UpgradeState{Current: o.current, Phase: "idle"},
		Usage:        usage,
		Limits:       protocol.PlanLimits{Windows: []protocol.PlanWindow{}},
		Machine:      protocol.MachineState{Cores: float64(runtime.NumCPU()), History: [][]float64{}},
		Sky:          o.sky(now, utcOffset),
		Theme:        protocol.ThemeState{Pick: "auto", Active: calendarTheme(now, utcOffset)},
		Map:          protocol.MapState{Pick: "office", Custom: []protocol.CustomMap{}},
		Prompts:      protocol.PromptsState{},
		LeaveOnMerge: protocol.LeaveOnMergeState{},
	}
}

// sky is the weather --weather pins, or a clear sky, over where the office's clock says it is.
func (o *Office) sky(now time.Time, utcOffset float64) protocol.SkyState {
	weather := o.cfg.Weather
	if weather == "" {
		weather = "clear"
	}
	intensity := 0.8
	if weather == "clear" {
		intensity = 0
	}
	// guessPlace (src/shared/sun.ts): the hemisphere from when the clocks change, the longitude from the zone.
	y := now.Year()
	_, jan := time.Date(y, 1, 1, 0, 0, 0, 0, time.Local).Zone()
	_, jul := time.Date(y, 7, 1, 0, 0, 0, 0, time.Local).Zone()
	s := protocol.SkyState{Lat: 40, Lon: float64(min(jan, jul)/60) / 60 * 15, UtcOffset: utcOffset, Weather: protocol.Weather(weather), Intensity: intensity}
	if jan > jul {
		s.Lat = -34
	}
	if o.cfg.RealTimeSky {
		yes := true
		s.RealTime = &yes
	}
	return s
}

// calendarTheme is the holiday it is on the office's calendar: Halloween all through October,
// Christmas all through December (src/shared/theme.ts).
func calendarTheme(now time.Time, utcOffset float64) *protocol.Theme {
	var t protocol.Theme
	switch now.UTC().Add(time.Duration(utcOffset) * time.Minute).Month() {
	case time.October:
		t = "halloween"
	case time.December:
		t = "christmas"
	default:
		return nil
	}
	return &t
}

// appVersion is the commit the office was built from, when it runs from the checkout it was built
// in, as the Node office reads it from its install (src/server/upgrade.ts).
func appVersion() *protocol.VersionInfo {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	dir := filepath.Dir(exe)
	for range 5 {
		var pkg struct{ Name string }
		if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil && json.Unmarshal(b, &pkg) == nil && pkg.Name == "agent-office" {
			if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
				return nil
			}
			out, err := exec.Command("git", "-C", dir, "log", "-1", "--format=%h%x00%s%x00%cI", "HEAD").Output()
			parts := strings.Split(strings.TrimSpace(string(out)), "\x00")
			if err != nil || len(parts) != 3 {
				return nil
			}
			return &protocol.VersionInfo{Sha: parts[0], Subject: parts[1], Date: parts[2]}
		}
		dir = filepath.Dir(dir)
	}
	return nil
}

// floorLater is the parts of a floor's view that aren't ported yet, as a new floor has them.
type floorLater struct {
	Workers    []protocol.WorkerInfo   `json:"workers"`
	Issues     board[protocol.GhIssue] `json:"issues"`
	Pulls      board[protocol.GhPull]  `json:"pulls"`
	Queue      protocol.QueueState     `json:"queue"`
	Decor      []protocol.Decoration   `json:"decor"`
	Plan       protocol.FloorPlan      `json:"plan"`
	Services   protocol.ServicesState  `json:"services"`
	Dog        *protocol.DogState      `json:"dog"`
	Ball       protocol.BallState      `json:"ball"`
	Cars       []protocol.CarState     `json:"cars"`
	Jail       protocol.JailState      `json:"jail"`
	Jukebox    protocol.JukeboxState   `json:"jukebox"`
	Whiteboard protocol.WhiteboardView `json:"whiteboard"`
	Meeting    protocol.MeetingState   `json:"meeting"`
	Cabinet    protocol.CabinetView    `json:"cabinet"`
}

// board is a floor's issues or pull requests board.
type board[T any] struct {
	Items     []T     `json:"items"`
	Error     *string `json:"error,omitzero"`
	FetchedAt float64 `json:"fetchedAt"`
	Loading   bool    `json:"loading"`
}

var parkedCars = func() []protocol.CarState {
	var cars []protocol.CarState
	if err := json.Unmarshal([]byte(shared.ParkedCars), &cars); err != nil {
		panic(err)
	}
	return cars
}()

// floorLater is floor f's (nil: the lobby's, or the roof's).
func (o *Office) floorLater(f *Floor) floorLater {
	l := floorLater{
		Workers:    []protocol.WorkerInfo{},
		Issues:     board[protocol.GhIssue]{Items: []protocol.GhIssue{}},
		Pulls:      board[protocol.GhPull]{Items: []protocol.GhPull{}},
		Queue:      protocol.QueueState{Tasks: []protocol.QueueTask{}},
		Decor:      []protocol.Decoration{},
		Plan:       protocol.FloorPlan{Labels: map[string]protocol.DeskLabel{}},
		Services:   protocol.ServicesState{Items: []protocol.ServiceInfo{}, Port: float64(o.cfg.Port)},
		Cars:       []protocol.CarState{},
		Jail:       protocol.JailState{Prisoners: []protocol.Prisoner{}},
		Jukebox:    protocol.JukeboxState{Track: shared.FirstTune},
		Whiteboard: protocol.WhiteboardView{Elements: []protocol.WbElement{}, People: []string{}},
		Meeting:    protocol.MeetingState{Past: []protocol.MeetingRecord{}},
		Cabinet:    protocol.CabinetView{Scores: []protocol.HighScore{}},
	}
	if o.cfg.DeployScript != "" {
		l.Services.Deploy = &o.cfg.DeployScript
	}
	if o.cfg.Tailnet != "" {
		l.Services.Tailnet = &o.cfg.Tailnet
	}
	if f != nil {
		l.Queue.MaxWorkers = 3
		l.Dog = restingDog(f.id)
		l.Cars = append(l.Cars, parkedCars...)
	}
	return l
}

// restingDog is a floor's dog as the office opens: lying on the lounge rug, dealt its name, coat and
// breed from the floor's id (dogDefaults in src/shared/dog.ts).
func restingDog(floorID string) *protocol.DogState {
	// By code point, each counted as its first UTF-16 unit, as `for (const ch of id) ch.charCodeAt(0)` does.
	var h uint32
	for _, r := range floorID {
		h = h*31 + uint32(utf16Units(string(r))[0])
	}
	stirred := (h ^ h>>16) * 0x45d9f3b
	spot := shared.DogLounge[rand.IntN(len(shared.DogLounge))]
	face := 1.5707963267948966 + (rand.Float64()*1.2 - 0.6)
	return &protocol.DogState{
		Name: shared.DogNames[h%uint32(len(shared.DogNames))], Coat: float64((h >> 8) % shared.DogCoats),
		Breed: protocol.DogBreed(shared.DogBreeds[(stirred>>16)%uint32(len(shared.DogBreeds))]),
		Path:  [][]float64{{spot[0], spot[1]}}, Act: "lie", Face: &face, Elapsed: 60_000,
	}
}
