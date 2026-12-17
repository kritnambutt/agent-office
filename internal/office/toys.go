package office

// The 3D office's things to play with on every floor: the basketball by the hoop, the cars in the
// garage and the lounge jukebox (src/server/ws/handlers/{ball,car,jukebox}.ts).

import (
	"math"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
	"github.com/kritnambutt/agent-office/internal/toys"
)

func init() {
	handle(map[string]handler{
		"ball.take":    ballMsg,
		"ball.throw":   ballMsg,
		"car.enter":    carSeat,
		"car.leave":    carSeat,
		"car.drive":    carDrive,
		"car.honk":     carHonk,
		"jukebox.play": jukeboxPlay,
		"jukebox.skip": jukeboxSkip,
		"jukebox.stop": jukeboxStop,
		"decor.add":    decorAdd,
		"decor.update": decorUpdate,
		"decor.remove": decorRemove,
	})
}

// floorToys is a floor's toys; o.mu guards them.
type floorToys struct {
	court   *toys.Court
	garage  *toys.Garage
	jukebox *toys.Jukebox
	// Everyone sent home on a map that keeps them (maps.go).
	jail *toys.Jail
	// The pictures on its walls.
	decor *toys.Decor
}

func openToys(f *Floor) {
	f.toys = floorToys{court: toys.NewCourt(nil), garage: toys.NewGarage(nil), jukebox: toys.OpenJukebox(f.def.dataDir(), nil), jail: toys.OpenJail(f.def.dataDir(), nil), decor: toys.OpenDecor(f.def.dataDir())}
}

func (o *Office) ballChanged(f *Floor) {
	o.toFloor(f, protocol.BallMsg{T: "ball", Ball: f.toys.court.State()}, false)
}

func (o *Office) carsChanged(f *Floor) {
	o.toFloor(f, protocol.CarsMsg{T: "cars", Cars: f.toys.garage.State()}, false)
}

func (o *Office) jukeboxChanged(f *Floor) {
	o.toFloor(f, protocol.JukeboxMsg{T: "jukebox", State: f.toys.jukebox.State()}, false)
}

// toysLeft lets go of what c had on floor f (the ball goes back under the hoop, a car they were in
// stays where they left it). It says what to tell that floor once they're off it.
func (o *Office) toysLeft(c *Client, f *Floor) []func() {
	if f == nil {
		return nil
	}
	var after []func()
	if f.toys.court.Left(c.id) {
		after = append(after, func() { o.ballChanged(f) })
	}
	if f.toys.garage.Leave(c.id) {
		after = append(after, func() { o.carsChanged(f) })
	}
	return after
}

func ballMsg(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	if f == nil {
		return
	}
	var changed bool
	if msg["t"] == "ball.take" {
		changed = f.toys.court.Take(c.id)
	} else {
		changed = f.toys.court.Throw(c.id, toys.Throw{X: num(msg["x"]), Y: num(msg["y"]), Z: num(msg["z"]), Vx: num(msg["vx"]), Vy: num(msg["vy"]), Vz: num(msg["vz"])})
	}
	// Whoever didn't get it (someone else caught it first) is told where it really is.
	if changed {
		o.ballChanged(f)
	} else {
		o.sendTo(c, protocol.BallMsg{T: "ball", Ball: f.toys.court.State()})
	}
}

func carSeat(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	if f == nil {
		return
	}
	var changed bool
	if msg["t"] == "car.enter" {
		seat, _ := msg["seat"].(string)
		changed = f.toys.garage.Enter(c.id, trunc(num(msg["car"])), seat)
	} else {
		changed = f.toys.garage.Leave(c.id)
	}
	// They hear back either way: someone who didn't get in learns who did.
	if changed {
		o.toNeighbors(c, protocol.CarsMsg{T: "cars", Cars: f.toys.garage.State()}, false)
	}
	yes := true
	o.sendTo(c, protocol.CarsMsg{T: "cars", Cars: f.toys.garage.State(), Answer: &yes})
}

func carDrive(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	if f == nil {
		return
	}
	car := trunc(num(msg["car"]))
	p, ok := f.toys.garage.Drive(c.id, car, toys.Pose{X: num(msg["x"]), Z: num(msg["z"]), RotY: num(msg["rotY"]), Speed: num(msg["speed"]), Steer: num(msg["steer"])})
	if ok {
		o.toNeighbors(c, protocol.CarMoveMsg{T: "car.move", Car: float64(car), X: p.X, Z: p.Z, RotY: p.RotY, Speed: p.Speed, Steer: p.Steer}, true)
	}
}

func carHonk(o *Office, c *Client, _ Msg) {
	f := o.floorOf(c)
	if f == nil {
		return
	}
	if car, ok := f.toys.garage.Honk(c.id); ok {
		o.toNeighbors(c, protocol.ServerCarHonkMsg{T: "car.honk", Car: float64(car)}, false)
	}
}

// trunc is Math.trunc as an index: anything that isn't a whole car is none.
func trunc(n float64) int {
	if math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 1e6 {
		return -1
	}
	return int(math.Trunc(n))
}

func jukeboxPlay(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	changed, why := f.toys.jukebox.Play(msg["track"], msg["url"], who)
	if why != "" {
		o.warn(c, why)
		return
	}
	if !changed {
		return
	}
	o.jukeboxChanged(f)
	if f.toys.jukebox.State().Track == shared.JukeboxStream {
		o.toastFloor(f, "📻 "+who+" tuned the jukebox to "+f.toys.jukebox.Title(), "info")
	} else {
		o.toastFloor(f, "🎵 "+who+" put on “"+f.toys.jukebox.Title()+"”", "info")
	}
}

func jukeboxSkip(o *Office, c *Client, _ Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	f.toys.jukebox.Skip(who)
	o.jukeboxChanged(f)
	o.toastFloor(f, "⏭️ "+who+" skipped to “"+f.toys.jukebox.Title()+"”", "info")
}

func jukeboxStop(o *Office, c *Client, _ Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil || !f.toys.jukebox.Stop(who) {
		return
	}
	o.jukeboxChanged(f)
	o.toastFloor(f, "🔇 "+who+" turned the jukebox off", "info")
}

// lobbyJukebox is what the lobby and the roof show: off, on the first tune.
func lobbyJukebox() protocol.JukeboxState {
	return protocol.JukeboxState{Track: shared.FirstTune, StartedAt: float64(time.Now().UnixMilli())}
}

func (o *Office) decorChanged(f *Floor) {
	o.toFloor(f, protocol.DecorMsg{T: "decor", Items: f.toys.decor.List()}, false)
}

// pictureName is how a toast names a picture: its title, or "a picture".
func pictureName(d protocol.Decoration) string {
	if d.Title != nil {
		return "“" + *d.Title + "”"
	}
	return "a picture"
}

func decorAdd(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	d, why := f.toys.decor.Add(msg["decor"], who)
	if why != "" {
		o.warn(c, why)
		return
	}
	o.decorChanged(f)
	o.toastFloor(f, "🖼️ "+who+" hung "+pictureName(d), "info")
}

func decorUpdate(o *Office, c *Client, msg Msg) {
	f := o.here(c)
	if f == nil {
		return
	}
	if _, why := f.toys.decor.Update(str(msg["id"], 32), msg["decor"]); why != "" {
		o.warn(c, why)
		return
	}
	o.decorChanged(f)
}

func decorRemove(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	d, ok := f.toys.decor.Remove(str(msg["id"], 32))
	if !ok {
		return
	}
	o.decorChanged(f)
	o.toastFloor(f, who+" took down "+pictureName(d), "info")
}
