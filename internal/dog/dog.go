package dog

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// ---- Its looks and its legs ---------------------------------------------------------------------

// BreedName is every breed it can be made, by name, and CoatNames every coat (src/shared/dog.ts).
var (
	BreedName map[string]string
	CoatNames []string
)

func init() {
	if json.Unmarshal([]byte(shared.DogBreedNames), &BreedName) != nil || json.Unmarshal([]byte(shared.DogCoatNames), &CoatNames) != nil {
		panic("dog: the shared breeds don't parse")
	}
}

const nameMax = 24

var controls = regexp.MustCompile("[\x00-\x1f\x7f]")

// CleanName takes control characters out and trims to 24; "" when nothing's left.
func CleanName(raw string) string {
	s := strings.TrimSpace(controls.ReplaceAllString(raw, ""))
	units := 0
	for i, r := range s {
		w := 1
		if r > 0xffff {
			w = 2
		}
		if units+w > nameMax {
			s = s[:i]
			break
		}
		units += w
	}
	return strings.TrimSpace(s)
}

// Pose is where the dog is, which way it faces, and whether it's still on its way.
type Pose struct {
	X, Z, Heading float64
	Moving        bool
}

// At is where the dog is t seconds into a leg along path at speed, ending up facing face.
func At(path []Pt, speed float64, face *float64, t float64) Pose {
	left := math.Max(0, t) * speed
	heading := 0.0
	if face != nil {
		heading = *face
	}
	for i := 1; i < len(path); i++ {
		dx, dz := path[i][0]-path[i-1][0], path[i][1]-path[i-1][1]
		l := math.Hypot(dx, dz)
		if l < 1e-6 {
			continue
		}
		heading = math.Atan2(dx, dz)
		if left < l {
			k := left / l
			return Pose{path[i-1][0] + dx*k, path[i-1][1] + dz*k, heading, true}
		}
		left -= l
	}
	end := path[len(path)-1]
	if face != nil {
		heading = *face
	}
	return Pose{end[0], end[1], heading, false}
}

// Defaults are the name, coat and breed a floor's dog is dealt from the floor's id (dogDefaults in
// src/shared/dog.ts), so it keeps them.
func Defaults(floorID string) (name string, coat int, breed string) {
	// By code point, each counted as its first UTF-16 unit, as `for (const ch of id) ch.charCodeAt(0)` does.
	var h uint32
	for _, r := range floorID {
		u := uint32(r)
		if r > 0xffff {
			u = 0xd800 + (uint32(r)-0x10000)>>10
		}
		h = h*31 + u
	}
	stirred := (h ^ h>>16) * 0x45d9f3b
	return shared.DogNames[h%uint32(len(shared.DogNames))], int((h >> 8) % shared.DogCoats), shared.DogBreeds[(stirred>>16)%uint32(len(shared.DogBreeds))]
}

// ---- Desks --------------------------------------------------------------------------------------

type desk struct {
	id                     string
	x, z, rotY             float64
	beanbag, room, station bool
}

var (
	desksOnce sync.Once
	desks     map[string]desk
)

func deskByID(id string) (desk, bool) {
	desksOnce.Do(func() {
		var seats []struct {
			ID      string `json:"id"`
			Beanbag bool   `json:"beanbag"`
			Room    bool   `json:"room"`
			Station string `json:"station"`
		}
		var spots map[string][3]float64
		if json.Unmarshal([]byte(shared.Seats), &seats) != nil || json.Unmarshal([]byte(shared.DeskSpots), &spots) != nil {
			panic("dog: the shared seats don't parse")
		}
		desks = map[string]desk{}
		for _, s := range seats {
			p := spots[s.ID]
			desks[s.ID] = desk{id: s.ID, x: p[0], z: p[1], rotY: p[2], beanbag: s.Beanbag, room: s.Room, station: s.Station != ""}
		}
	})
	d, ok := desks[id]
	return d, ok
}

// point is in the desk's own frame: t along its width, s out toward the side the worker sits on.
func (d desk) point(t, s float64) Pt {
	return Pt{d.x + math.Cos(d.rotY)*t + math.Sin(d.rotY)*s, d.z - math.Sin(d.rotY)*t + math.Cos(d.rotY)*s}
}

// CallsFor is whether worker w needs input and nobody has answered yet.
func CallsFor(w protocol.WorkerInfo) bool {
	_, ok := deskByID(w.DeskId)
	return w.Status == "needs_input" && !w.Acked && ok
}

// ---- Its day ------------------------------------------------------------------------------------

const (
	trot  = 1.3
	run   = 3.4
	petMs = 2600
)

type mode int

const (
	lounging mode = iota
	napping
	wandering
	following
	barking
	petted
)

// Env is the floor round the dog. Its own timers call Run, which runs what they do with the office
// locked; everything else is called with it locked already.
type Env struct {
	Workers func() []protocol.WorkerInfo
	// People is everyone on the floor, where they stand now.
	People func() []protocol.PeerInfo
	// Send tells everyone on the floor where it's off to.
	Send func(protocol.DogState)
	// Wing is how many rows the floor's back office is built out.
	Wing func() int
	Run  func(func())
}

type leg struct {
	path      []Pt
	speed     float64
	act       string
	face      *float64
	workerID  string
	following string
	petBy     string
	start     time.Time
}

// Dog is a floor's dog. Its name, breed and coat are kept in the floor's dog.json.
type Dog struct {
	floorID      string
	file         string
	env          Env
	name         string
	fallbackName string
	coat         int
	breed        string
	leg          leg
	mode         mode
	timer        *time.Timer
	// gen is the timer last set: one that fires after another took its place does nothing.
	gen     int
	calling map[string]time.Time
	exit    *Pt
	follow  *struct {
		id    string
		until time.Time
	}
	waking  bool
	lastPet time.Time
	stopped bool
	rnd     func() float64
}

func (d *Dog) rand(a, b float64) float64 { return a + d.rnd()*(b-a) }

func ms(n float64) time.Duration { return time.Duration(n * float64(time.Millisecond)) }

func toward(from, to Pt) float64 { return math.Atan2(to[0]-from[0], to[1]-from[1]) }

func dist(a, b Pt) float64 { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

// New is floor floorID's dog, lying on the lounge rug and up and about a few seconds later.
func New(floorID, dataDir string, env Env) *Dog {
	name, coat, breed := Defaults(floorID)
	d := &Dog{floorID: floorID, file: filepath.Join(dataDir, "dog.json"), env: env, name: name, fallbackName: name, coat: coat, breed: breed, calling: map[string]time.Time{}, rnd: rand.Float64}
	d.load()
	spot := shared.DogLounge[rand.IntN(len(shared.DogLounge))]
	face := math.Pi/2 + d.rand(-0.6, 0.6)
	d.leg = leg{path: []Pt{spot}, act: "lie", face: &face, start: time.Now().Add(-time.Minute)}
	d.wake(ms(d.rand(3000, 8000)), d.think)
	return d
}

func ptr[T any](v T) *T { return &v }

// View is the dog as it is now, for whoever arrives on the floor.
func (d *Dog) View() protocol.DogState {
	path := make([][]float64, len(d.leg.path))
	for i, p := range d.leg.path {
		path[i] = []float64{p[0], p[1]}
	}
	s := protocol.DogState{Name: d.name, Coat: float64(d.coat), Breed: protocol.DogBreed(d.breed), Path: path, Speed: d.leg.speed, Act: protocol.DogAct(d.leg.act), Face: d.leg.face, Elapsed: float64(time.Since(d.leg.start).Milliseconds())}
	if d.leg.workerID != "" {
		s.WorkerId = ptr(d.leg.workerID)
	}
	if d.leg.following != "" {
		s.Following = ptr(d.leg.following)
	}
	if d.leg.petBy != "" {
		s.PetBy = ptr(d.leg.petBy)
	}
	return s
}

// Name is what it's called.
func (d *Dog) Name() string { return d.name }

// here is where it is right now.
func (d *Dog) here() Pt {
	p := At(d.leg.path, d.leg.speed, d.leg.face, time.Since(d.leg.start).Seconds())
	return Pt{p.X, p.Z}
}

// OnWorker is a worker on its floor changing.
func (d *Dog) OnWorker(w protocol.WorkerInfo) {
	calls := CallsFor(w)
	if _, was := d.calling[w.Id]; calls && !was {
		d.calling[w.Id] = time.Now()
		// Drop everything, except finishing a pat.
		if d.mode != barking && d.mode != petted {
			d.wake(0, d.think)
			return
		}
	} else if !calls && was {
		delete(d.calling, w.Id)
		if d.mode == barking && d.leg.workerID == w.Id {
			d.wake(ms(d.rand(800, 1600)), d.think)
			return
		}
	}
	// Its worker stopped working: time to get up.
	if d.mode == napping && !d.waking && d.leg.workerID == w.Id && w.Status != "working" {
		d.waking = true
		d.wake(ms(d.rand(1500, 4000)), d.think)
	}
}

// OnWorkerGone is a worker leaving its floor.
func (d *Dog) OnWorkerGone(id string) {
	delete(d.calling, id)
	if (d.mode == barking || d.mode == napping) && d.leg.workerID == id {
		d.wake(ms(d.rand(800, 1600)), d.think)
	}
}

// Pet is someone giving it a pat: it stops, turns to them and wags for everyone to see.
func (d *Dog) Pet(by protocol.PeerInfo) bool {
	if by.Floor == nil || *by.Floor != d.floorID || by.Y > 1 {
		return false
	}
	now := time.Now()
	if now.Sub(d.lastPet) < 400*time.Millisecond {
		return false
	}
	at := d.here()
	if math.Hypot(by.X-at[0], by.Z-at[1]) > 3.5 {
		return false
	}
	d.lastPet = now
	worker := ""
	if d.mode == barking || d.mode == napping {
		worker = d.leg.workerID
	}
	d.mode = petted
	d.go_([]Pt{at}, 0, "wag", leg{face: ptr(toward(at, Pt{by.X, by.Z})), petBy: by.Name, workerID: worker})
	d.wake(petMs*time.Millisecond, func() {
		// Back to the worker that needs someone; otherwise tag along with whoever petted it for a bit.
		if d.nextCall() != nil {
			d.think()
			return
		}
		for _, p := range d.env.People() {
			if p.Id == by.Id {
				if p.Y < 0.5 && d.rnd() < 0.7 {
					d.startFollow(p.Id, ms(d.rand(10_000, 20_000)))
					return
				}
				break
			}
		}
		d.think()
	})
	return true
}

// Rename renames it ("" goes back to its first name), and says what it's called now.
func (d *Dog) Rename(raw string) string {
	d.name = CleanName(raw)
	if d.name == "" {
		d.name = d.fallbackName
	}
	d.save()
	d.send()
	return d.name
}

// SetBreed makes it another breed; false when there's no such breed.
func (d *Dog) SetBreed(raw any) bool {
	b, _ := raw.(string)
	if _, ok := BreedName[b]; !ok {
		return false
	}
	d.breed = b
	d.save()
	d.send()
	return true
}

// SetCoat gives it another coat; false when there's no such coat.
func (d *Dog) SetCoat(raw any) bool {
	c, ok := raw.(float64)
	if !ok || c != math.Trunc(c) || c < 0 || int(c) >= len(CoatNames) {
		return false
	}
	d.coat = int(c)
	d.save()
	d.send()
	return true
}

// Breed is what kind of dog it is.
func (d *Dog) Breed() string { return d.breed }

// Stop is its floor closing.
func (d *Dog) Stop() {
	d.stopped = true
	if d.timer != nil {
		d.timer.Stop()
	}
}

func (d *Dog) save() {
	b, _ := json.MarshalIndent(map[string]any{"name": d.name, "breed": d.breed, "coat": d.coat}, "", "  ")
	if err := os.WriteFile(d.file, b, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "agent-office: couldn't save the dog's name: %v\n", err)
	}
}

func (d *Dog) load() {
	b, err := os.ReadFile(d.file)
	if err != nil {
		return
	}
	var saved map[string]any
	if json.Unmarshal(b, &saved) != nil {
		return
	}
	if n, ok := saved["name"].(string); ok && CleanName(n) != "" {
		d.name = CleanName(n)
	}
	if b, ok := saved["breed"].(string); ok && BreedName[b] != "" {
		d.breed = b
	}
	if c, ok := saved["coat"].(float64); ok && c == math.Trunc(c) && c >= 0 && int(c) < len(CoatNames) {
		d.coat = int(c)
	}
}

func (d *Dog) send() { d.env.Send(d.View()) }

func (d *Dog) wake(after time.Duration, fn func()) {
	if d.timer != nil {
		d.timer.Stop()
	}
	d.gen++
	if d.stopped {
		return
	}
	gen := d.gen
	d.timer = time.AfterFunc(after, func() {
		d.env.Run(func() {
			if gen == d.gen && !d.stopped {
				fn()
			}
		})
	})
}

// go_ starts a leg from where it is now.
func (d *Dog) go_(path []Pt, speed float64, act string, extra leg) {
	extra.path, extra.speed, extra.act, extra.start = path, speed, act, time.Now()
	d.leg = extra
	d.send()
}

func (d *Dog) grid() *Grid {
	if d.env.Wing == nil {
		return OfficeGrid(0)
	}
	return OfficeGrid(d.env.Wing())
}

// walkTo walks to `to` (out from under a desk first, if it's under one) and says how long that takes.
func (d *Dog) walkTo(to Pt, speed float64, act string, extra leg, last *Pt) time.Duration {
	g := d.grid()
	from := d.here()
	pts := []Pt{from}
	start := from
	// Still under the desk (or on its way in), not just somewhere on the way there.
	if d.exit != nil && !g.Walkable(from[0], from[1]) {
		pts = append(pts, *d.exit)
		start = *d.exit
	}
	d.exit = nil
	pts = append(pts, g.Route(start, to)[1:]...)
	if last != nil {
		pts = append(pts, *last)
	}
	d.go_(pts, speed, act, extra)
	if speed <= 0 {
		return 0
	}
	return ms(pathLength(pts) / speed * 1000)
}

// nextCall is the worker that has waited longest for an answer.
func (d *Dog) nextCall() *protocol.WorkerInfo {
	byID := map[string]protocol.WorkerInfo{}
	for _, w := range d.env.Workers() {
		byID[w.Id] = w
	}
	var best *protocol.WorkerInfo
	var since time.Time
	for id, t := range d.calling {
		w, ok := byID[id]
		if !ok || !CallsFor(w) {
			delete(d.calling, id)
			continue
		}
		if best == nil || t.Before(since) {
			best, since = &w, t
		}
	}
	return best
}

// think picks what to do next.
func (d *Dog) think() {
	if d.stopped {
		return
	}
	d.waking = false
	if call := d.nextCall(); call != nil {
		d.barkAt(*call)
		return
	}
	// Only at a desk or a bean bag: a board agent's kiosk has nothing to curl up under.
	var busy []protocol.WorkerInfo
	for _, w := range d.env.Workers() {
		if k, ok := deskByID(w.DeskId); ok && w.Status == "working" && !k.station {
			busy = append(busy, w)
		}
	}
	var people []protocol.PeerInfo
	for _, p := range d.env.People() {
		if p.Y < 0.5 {
			people = append(people, p)
		}
	}
	type option struct {
		weight float64
		fn     func()
	}
	pick := func(a, b float64, when bool) float64 {
		if when {
			return a
		}
		return b
	}
	options := []option{{pick(1, 2.5, d.mode == lounging), d.lounge}, {1.5, d.wander}}
	if len(busy) > 0 {
		options = append(options, option{pick(1.5, 3, d.mode == napping), func() { d.nap(busy[int(d.rnd()*float64(len(busy)))]) }})
	}
	if len(people) > 0 {
		options = append(options, option{pick(0.5, 2, d.mode == following), func() {
			d.startFollow(people[int(d.rnd()*float64(len(people)))].Id, ms(d.rand(15_000, 30_000)))
		}})
	}
	total := 0.0
	for _, o := range options {
		total += o.weight
	}
	roll := d.rnd() * total
	for _, o := range options {
		if roll -= o.weight; roll <= 0 {
			o.fn()
			return
		}
	}
	options[0].fn()
}

func (d *Dog) lounge() {
	d.mode = lounging
	at := d.here()
	var spots []Pt
	for _, p := range shared.DogLounge {
		if dist(p, at) > 1 {
			spots = append(spots, p)
		}
	}
	spot := spots[int(d.rnd()*float64(len(spots)))]
	// Settles down facing the TV, more or less.
	took := d.walkTo(spot, trot, "lie", leg{face: ptr(math.Pi/2 + d.rand(-0.7, 0.7))}, nil)
	d.wake(took+ms(d.rand(20_000, 45_000)), d.think)
}

func (d *Dog) wander() {
	d.mode = wandering
	g := d.grid()
	at := d.here()
	spot := at
	room := shared.RoomBox
	for range 30 {
		p := Pt{d.rand(room[0]+1, room[1]-1), d.rand(room[2]+1, room[3]-1)}
		if g.Walkable(p[0], p[1]) && dist(p, at) > 4 {
			spot = p
			break
		}
	}
	took := d.walkTo(spot, trot, "sniff", leg{}, nil)
	d.wake(took+ms(d.rand(4000, 9000)), d.think)
}

// nap curls it up under a busy worker's desk, at its feet.
func (d *Dog) nap(w protocol.WorkerInfo) {
	k, _ := deskByID(w.DeskId)
	d.mode = napping
	side := d.sideOf(k)
	// A bean bag has no desk to get under, so it curls up beside it, on whichever side has room.
	if p := k.point(side*1.05, 0.1); k.beanbag && !d.grid().Walkable(p[0], p[1]) {
		side = -side
	}
	approach, under := k.point(side*0.8, 1.3), k.point(side*0.45, 0.15)
	if k.beanbag {
		approach, under = k.point(side*1.3, 1.2), k.point(side*1.05, 0.1)
	}
	// Head out toward the chair.
	took := d.walkTo(approach, trot, "nap", leg{workerID: w.Id, face: ptr(k.rotY)}, &under)
	d.exit = &approach
	d.wake(took+ms(d.rand(30_000, 70_000)), d.think)
}

func (d *Dog) startFollow(id string, after time.Duration) {
	d.mode = following
	d.follow = &struct {
		id    string
		until time.Time
	}{id, time.Now().Add(after)}
	d.followStep()
}

// followStep is every second or so: keep up with them, and sit when they stop.
func (d *Dog) followStep() {
	f := d.follow
	var p *protocol.PeerInfo
	if f != nil {
		for _, q := range d.env.People() {
			if q.Id == f.id {
				p = &q
				break
			}
		}
	}
	// Gone upstairs: it doesn't do stairs.
	if f == nil || p == nil || time.Now().After(f.until) || p.Y > 1.5 {
		d.follow = nil
		d.think()
		return
	}
	g := d.grid()
	person := Pt{p.X, p.Z}
	behind, _ := g.NearestWalkable(Pt{p.X - math.Sin(p.RotY)*1.1, p.Z - math.Cos(p.RotY)*1.1})
	end := d.leg.path[len(d.leg.path)-1]
	along := d.leg.act == "sit" && d.leg.following == p.Id
	// Someone standing still who just turns around doesn't need it circling round behind them.
	settled := along && ((!p.Moving && dist(end, person) < 1.8 && dist(end, person) > 0.4) || dist(end, behind) < 0.8)
	if !settled {
		at := d.here()
		if dist(at, behind) < 0.8 {
			d.go_([]Pt{at}, 0, "sit", leg{face: ptr(toward(at, person)), following: p.Id})
		} else {
			speed := 1.8
			if dist(at, behind) > 4 {
				speed = run * 0.8
			}
			d.walkTo(behind, speed, "sit", leg{face: ptr(toward(behind, person)), following: p.Id}, nil)
		}
	}
	d.wake(900*time.Millisecond, d.followStep)
}

// barkAt runs it to the desk of a worker that needs input, to bark at it.
func (d *Dog) barkAt(w protocol.WorkerInfo) {
	k, _ := deskByID(w.DeskId)
	already := d.mode == barking && d.leg.workerID == w.Id
	d.mode = barking
	d.follow = nil
	if !already {
		side := d.sideOf(k)
		// At a board agent, out in front of its kiosk, looking up at the agent behind it.
		spot, look := k.point(side*0.75, 1.45), k.point(0, 0.9)
		if k.station {
			spot, look = k.point(side*0.6, -1.1), k.point(0, shared.KioskStand)
		}
		d.walkTo(spot, run, "bark", leg{workerID: w.Id, face: ptr(toward(spot, look))}, nil)
	}
	// Checks now and then that it's still the one to bark at.
	d.wake(5*time.Second, d.think)
}

// sideOf is which end of a desk (-1 or +1 along its width) is nearer.
func (d *Dog) sideOf(k desk) float64 {
	at := d.here()
	s := 1.3
	if k.station {
		s = -1.1
	}
	if dist(at, k.point(1, s)) <= dist(at, k.point(-1, s)) {
		return 1
	}
	return -1
}
