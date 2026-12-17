package toys

import (
	"encoding/json"
	"math"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// honkEvery is how often one person can honk, at most.
const honkEvery = 250 * time.Millisecond

// Pose is where a car is and how it's going.
type Pose struct {
	X     float64 `json:"x"`
	Z     float64 `json:"z"`
	RotY  float64 `json:"rotY"`
	Speed float64 `json:"speed"`
	Steer float64 `json:"steer"`
}

// Garage is a floor's cars: who's in each one, and where its driver last said it is. Each driver's
// page drives its own car and the office passes it on. Nothing is saved: when the office restarts,
// every car is back in its spot. The office's lock guards it.
type Garage struct {
	cars   []protocol.CarState
	honked map[string]time.Time
	now    func() time.Time
}

func NewGarage(now func() time.Time) *Garage {
	if now == nil {
		now = time.Now
	}
	return &Garage{cars: Parked(), honked: map[string]time.Time{}, now: now}
}

// Parked is the garage as every floor's starts out.
func Parked() []protocol.CarState {
	var cars []protocol.CarState
	if err := json.Unmarshal([]byte(shared.ParkedCars), &cars); err != nil {
		panic(err)
	}
	return cars
}

// State is every car as it is now.
func (g *Garage) State() []protocol.CarState {
	out := make([]protocol.CarState, len(g.cars))
	copy(out, g.cars)
	return out
}

func (g *Garage) seatOf(id string) (int, string) {
	for i, c := range g.cars {
		if c.Driver != nil && *c.Driver == id {
			return i, "driver"
		}
		if c.Passenger != nil && *c.Passenger == id {
			return i, "passenger"
		}
	}
	return -1, ""
}

// Enter is id getting into seat of car car, out of wherever they were: only if it's free.
func (g *Garage) Enter(id string, car int, seat string) bool {
	if car < 0 || car >= len(g.cars) {
		return false
	}
	c := &g.cars[car]
	var at **string
	switch seat {
	case "driver":
		at = &c.Driver
	case "passenger":
		at = &c.Passenger
	default:
		return false
	}
	if *at != nil {
		return false
	}
	g.Leave(id)
	who := id
	*at = &who
	return true
}

// Leave is id getting out (or leaving the floor or the office). A car nobody's driving stops where
// it is. It says whether they were in one.
func (g *Garage) Leave(id string) bool {
	delete(g.honked, id)
	i, seat := g.seatOf(id)
	if i < 0 {
		return false
	}
	c := &g.cars[i]
	if seat == "driver" {
		c.Driver, c.Speed, c.Steer = nil, 0, 0
	} else {
		c.Passenger = nil
	}
	return true
}

// Drive is car car's driver saying where it's got to: where the office has it now, to pass on.
// Nothing from anyone else, or from off the pavement.
func (g *Garage) Drive(id string, car int, p Pose) (Pose, bool) {
	if car < 0 || car >= len(g.cars) {
		return Pose{}, false
	}
	c := &g.cars[car]
	if c.Driver == nil || *c.Driver != id {
		return Pose{}, false
	}
	for _, v := range []float64{p.X, p.Z, p.RotY, p.Speed, p.Steer} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return Pose{}, false
		}
	}
	if !Paved(p.X, p.Z) {
		return Pose{}, false
	}
	c.X, c.Z = p.X, p.Z
	c.RotY = math.Atan2(math.Sin(p.RotY), math.Cos(p.RotY))
	c.Speed = min(shared.DriveTop, max(-shared.DriveReverse, p.Speed))
	c.Steer = min(shared.DriveSteer, max(-shared.DriveSteer, p.Steer))
	return Pose{X: c.X, Z: c.Z, RotY: c.RotY, Speed: c.Speed, Steer: c.Steer}, true
}

// Honk is id leaning on the horn: the car they're in, unless they only just did.
func (g *Garage) Honk(id string) (int, bool) {
	i, _ := g.seatOf(id)
	if i < 0 {
		return 0, false
	}
	now := g.now()
	if at, ok := g.honked[id]; ok && now.Sub(at) < honkEvery {
		return 0, false
	}
	g.honked[id] = now
	return i, true
}

var loopPath = func() [][2]float64 {
	var p [][2]float64
	if err := json.Unmarshal([]byte(shared.LoopPath), &p); err != nil {
		panic(err)
	}
	return p
}()

// Paved is whether (x, z) is on the pavement: the garage, the lots, the street, or the scenic loop
// (paved() in src/shared/garage.ts).
func Paved(x, z float64) bool {
	for _, b := range shared.Pavement {
		if x >= b[0] && x <= b[1] && z >= b[2] && z <= b[3] {
			return true
		}
	}
	// Within LoopPaved of one of the loop's stretches (nearLoop in src/shared/scenic.ts).
	lim := shared.LoopPaved
	for i := 0; i+1 < len(loopPath); i++ {
		a, b := loopPath[i], loopPath[i+1]
		if x < min(a[0], b[0])-lim || x > max(a[0], b[0])+lim || z < min(a[1], b[1])-lim || z > max(a[1], b[1])+lim {
			continue
		}
		ex, ez := b[0]-a[0], b[1]-a[1]
		len2 := ex*ex + ez*ez
		if len2 == 0 {
			len2 = 1
		}
		k := max(0, min(1, ((x-a[0])*ex+(z-a[1])*ez)/len2))
		px, pz := a[0]+ex*k, a[1]+ez*k
		if math.Sqrt((x-px)*(x-px)+(z-pz)*(z-pz)) <= lim {
			return true
		}
	}
	return false
}
