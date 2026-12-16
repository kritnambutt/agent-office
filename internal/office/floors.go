package office

// The building's floors: the elevator's list of them, and riding it between them and up to the
// roof (src/server/office/floors.ts, navigation.ts and src/server/ws/handlers/floors.ts).

import (
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

func init() {
	handle(map[string]handler{
		"floor.go":          floorGo,
		"floor.projectsDir": floorProjectsDir,
	})
}

func (o *Office) floor(id string) *Floor {
	for _, f := range o.floors {
		if f.id == id {
			return f
		}
	}
	return nil
}

// floorOf is the floor c is on, if they're on one.
func (o *Office) floorOf(c *Client) *Floor {
	if c.peer.Floor == nil {
		return nil
	}
	return o.floor(*c.peer.Floor)
}

// arrivalFloor is where someone arriving goes: the floor they asked for, else the first one there is.
func (o *Office) arrivalFloor(wanted string) *Floor {
	if f := o.floor(wanted); wanted != "" && f != nil {
		return f
	}
	if len(o.floors) > 0 {
		return o.floors[0]
	}
	return nil
}

func (o *Office) people(f *Floor) int {
	n := 0
	for _, c := range o.clients {
		if c.peer.Floor != nil && *c.peer.Floor == f.id {
			n++
		}
	}
	return n
}

// floorInfos is every floor, for the elevator.
func (o *Office) floorInfos() []protocol.FloorInfo {
	out := make([]protocol.FloorInfo, 0, len(o.floors))
	for _, f := range o.floors {
		out = append(out, f.info(o.people(f), o.building.isLocal(f.id)))
	}
	return out
}

// floorsChanged tells everyone the elevator's list, once things settle: its counts change with every
// worker update, so at most a few times a second, and only when it's different.
func (o *Office) floorsChanged() {
	if o.floorsTimer != nil {
		return
	}
	o.floorsTimer = time.AfterFunc(250*time.Millisecond, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.floorsTimer = nil
		list := o.floorInfos()
		frame := string(encode(list))
		if frame == o.floorsSent {
			return
		}
		o.floorsSent = frame
		o.broadcast(protocol.FloorsMsg{T: "floors", Floors: list}, "", false)
	})
}

// goToFloor takes c to another floor: everyone sees them leave and arrive, and they get the new
// floor's everything. They arrive in the elevator, or at the spot they came by.
func (o *Office) goToFloor(c *Client, f *Floor, at *spot) {
	if c.peer.Floor != nil && *c.peer.Floor == f.id {
		return
	}
	o.leave(c, at)
	c.peer.Floor = &f.id
	o.sendTo(c, floorEnter{T: "floor.enter", Peers: o.peers(), floorView: o.floorView(f)})
	o.screensOf(c, f)
	o.arrived(c)
	o.floorsChanged()
}

// goToRoof takes c up to the rooftop bar, by elevator.
func (o *Office) goToRoof(c *Client) {
	if c.peer.Floor != nil && *c.peer.Floor == shared.Roof {
		return
	}
	o.leave(c, nil)
	roof := shared.Roof
	c.peer.Floor = &roof
	o.sendTo(c, floorEnter{T: "floor.enter", Peers: o.peers(), floorView: o.roofView()})
	o.arrived(c)
	o.floorsChanged()
}

// leave takes c off the floor (or the roof) they were on, to at on the next one, or into its elevator car.
func (o *Office) leave(c *Client, at *spot) {
	o.leftFloor(c, o.floorOf(c))
	s := spot{}
	if at != nil {
		s = *at
	} else {
		e := elevatorSpot()
		s = spot{X: e.X, Z: e.Z}
	}
	p := &c.peer
	p.X, p.Y, p.Z, p.RotY, p.Moving = s.X, s.Y, s.Z, s.RotY, false
	// What they were doing there stays there: a seat, the golf tee, a dart; an issue card belongs to
	// the board it came off, and a drink stays at the bar.
	p.Seat, p.Golfing, p.Throwing, p.Carrying, p.Drink = nil, nil, nil, nil, nil
}

func (o *Office) arrived(c *Client) {
	o.broadcast(protocol.PeerUpdateMsg{T: "peer.update", Peer: c.peer}, c.id, false)
}

func floorGo(o *Office, c *Client, msg Msg) {
	if msg["floor"] == shared.Roof {
		if len(o.floors) > 0 {
			o.goToRoof(c)
		} else {
			o.warn(c, "There is no building to go up on yet")
		}
		return
	}
	f := o.floor(str(msg["floor"], 64))
	if f == nil {
		o.warn(c, "No such floor")
		return
	}
	o.goToFloor(c, f, arrivalSpot(msg["at"]))
}

type projectsDirMsg struct {
	T     string                    `json:"t"`
	State protocol.ProjectsDirState `json:"state"`
}

func floorProjectsDir(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	// It's a folder on the office's machine that gh writes into: admins pick it.
	err := "Only admins can move the workspace folder"
	if o.meOf(c.accountID).Admin {
		err = o.building.setProjectsDir(str(msg["dir"], 1024), who)
	}
	o.warn(c, err)
	if err != "" {
		return
	}
	state := o.building.projectsDirState()
	o.broadcast(projectsDirMsg{"projectsDir", state}, "", false)
	if state.Custom {
		o.toastAll("📁 "+who+" moved the workspace folder to "+state.Dir, "info")
	} else {
		o.toastAll("📁 "+who+" put the workspace folder back to "+state.Dir, "info")
	}
}
