// Package toys is the 3D office's things to play with on each floor: the basketball, the cars in
// the garage and the lounge jukebox (src/server/court.ts, garage.ts, jukebox.ts).
package toys

import (
	"math"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// pickEvery is how often one person can pick the ball up, at most: and so throw it, as it has to be
// in their hands.
const pickEvery = 150 * time.Millisecond

// Throw is where a ball left someone's hands, and how fast.
type Throw struct{ X, Y, Z, Vx, Vy, Vz float64 }

// Court is a floor's basketball: who has it in their hands, or how it was last thrown. Each page
// flies the ball from the throw itself (src/shared/hoop.ts). Not safe for concurrent use: the
// office's lock guards it.
type Court struct {
	holder string
	shot   *protocol.BallShot
	shotAt time.Time
	last   map[string]time.Time
	now    func() time.Time
}

func NewCourt(now func() time.Time) *Court {
	if now == nil {
		now = time.Now
	}
	return &Court{last: map[string]time.Time{}, now: now}
}

// State is the ball as it is now, for the floor's pages.
func (c *Court) State() protocol.BallState {
	if c.holder != "" {
		h := c.holder
		return protocol.BallState{Holder: &h}
	}
	if c.shot == nil {
		return protocol.BallState{}
	}
	s := *c.shot
	s.Elapsed = max(0, float64(c.now().Sub(c.shotAt).Milliseconds()))
	return protocol.BallState{Shot: &s}
}

// Take is id picking the ball up (or catching it): only if nobody else has it. It says whether
// anything changed.
func (c *Court) Take(id string) bool {
	if c.holder != "" || c.tooSoon(id) {
		return false
	}
	c.holder, c.shot = id, nil
	return true
}

// Throw is id throwing the ball they have (or dropping it, slowly).
func (c *Court) Throw(id string, t Throw) bool {
	if c.holder != id || !ThrowOK(t) {
		return false
	}
	c.holder = ""
	c.shot = &protocol.BallShot{X: t.X, Y: t.Y, Z: t.Z, Vx: t.Vx, Vy: t.Vy, Vz: t.Vz, By: id}
	c.shotAt = c.now()
	return true
}

// Left is id gone from the floor (or the office): the ball in their hands goes back under the hoop.
// It says whether it did.
func (c *Court) Left(id string) bool {
	delete(c.last, id)
	if c.holder != id {
		return false
	}
	c.holder, c.shot = "", nil
	return true
}

func (c *Court) tooSoon(id string) bool {
	now := c.now()
	if at, ok := c.last[id]; ok && now.Sub(at) < pickEvery {
		return true
	}
	c.last[id] = now
	return false
}

// ThrowOK is whether a throw could have happened: from inside the office (or the balcony), under
// the ceiling, no faster than anyone throws (throwOk in src/shared/hoop.ts).
func ThrowOK(t Throw) bool {
	for _, v := range []float64{t.X, t.Y, t.Z, t.Vx, t.Vy, t.Vz} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	if math.Sqrt(t.Vx*t.Vx+t.Vy*t.Vy+t.Vz*t.Vz) > shared.BallMaxSpeed+1e-6 {
		return false
	}
	const slack = 1
	if t.Y < -0.5-slack || t.Y > shared.WallHeight+slack {
		return false
	}
	r, b := shared.RoomBox, shared.BalconyBox
	room := t.X > r[0]-slack && t.X < r[1]+slack && t.Z > r[2]-slack && t.Z < r[3]+slack
	balcony := t.X > b[0]-slack && t.X < b[1]+slack && t.Z > b[2]-1-slack && t.Z < b[3]+slack
	return room || balcony
}
