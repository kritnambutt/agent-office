package office

// The building's floors: the elevator's list of them, and riding it between them and up to the
// roof (src/server/office/floors.ts, navigation.ts and src/server/ws/handlers/floors.ts).

import (
	"log"
	"os"
	"slices"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

func init() {
	handle(map[string]handler{
		"floor.go":          floorGo,
		"floor.projectsDir": floorProjectsDir,
		"floor.repos":       floorRepos,
		"floor.browse":      floorBrowse,
		"floor.add":         floorAdd,
		"floor.cancel":      floorCancel,
		"floor.remove":      floorRemove,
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
	yes := true
	for _, d := range o.building.pending() {
		i := protocol.FloorInfo{Id: d.ID, Name: d.Name, Dir: d.Dir, Palette: float64(d.Palette), AddedBy: d.AddedBy, AddedAt: d.AddedAt, Cloning: &yes, Clone: o.building.cloneProgress(d.ID)}
		if d.Repo != "" {
			i.Repo = &d.Repo
		}
		out = append(out, i)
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
	was := o.floorOf(c)
	// The arcade downstairs stays downstairs.
	o.stopPlaying(c, was)
	c.afterArrive = append(o.toysLeft(c, was), o.whiteboardLeft(c, was)...)
	o.leftFloor(c, was)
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
	// What they let go of on the floor they left, now they're off it.
	after := c.afterArrive
	c.afterArrive = nil
	for _, then := range after {
		then()
	}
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
	id := str(msg["floor"], 64)
	f := o.floor(id)
	if f == nil {
		if slices.ContainsFunc(o.building.pending(), func(d FloorDef) bool { return d.ID == id }) {
			o.warn(c, "That floor is still being cloned — it'll be ready in a moment")
		} else {
			o.warn(c, "No such floor")
		}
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

// toLobby takes c out to the lobby, where the elevator has nowhere to go: the building's last floor
// was taken off.
func (o *Office) toLobby(c *Client) {
	o.leave(c, nil)
	c.peer.Floor = nil
	o.sendTo(c, floorEnter{T: "floor.enter", Peers: o.peers(), floorView: o.floorView(nil)})
	o.arrived(c)
}

// closeFloor takes f off the building (already out of floors.json): everyone on it rides the
// elevator to the next floor, or out to the lobby if it was the last (the roof goes with it), and
// its workers stop.
func (o *Office) closeFloor(f *Floor, who string) {
	name := f.def.Name
	var next *Floor
	for _, g := range o.floors {
		if g != f {
			next = g
			break
		}
	}
	// The list without it first, so nobody arrives somewhere (the lobby's panel) that still shows it.
	list := slices.DeleteFunc(o.floorInfos(), func(i protocol.FloorInfo) bool { return i.Id == f.id })
	o.floorsSent = string(encode(list))
	o.broadcast(protocol.FloorsMsg{T: "floors", Floors: list}, "", false)
	for _, c := range o.clients {
		on := c.peer.Floor != nil && (*c.peer.Floor == f.id || next == nil && *c.peer.Floor == shared.Roof)
		switch {
		case on && next != nil:
			o.goToFloor(c, next, nil)
			o.sendTo(c, toast{"toast", "🛗 " + who + " took " + name + " off the building, so you rode the elevator to " + next.def.Name, "warn"})
		case on:
			o.toLobby(c)
			o.sendTo(c, toast{"toast", "🛗 " + who + " took " + name + ", the last floor, off the building", "warn"})
		default:
			o.sendTo(c, toast{"toast", "🛗 " + who + " took " + name + " off the building", "info"})
		}
	}
	o.floors = slices.DeleteFunc(o.floors, func(g *Floor) bool { return g == f })
	f.stopLanding()
	f.dog.Stop()
	// Outside the lock: the workers' last events still take it on their way out.
	go f.shutdown(false)
	o.floorsChanged()
	// Its workers made room under the worker limit.
	o.countWorkers()
}

// shutdown stops what a floor keeps going; with keep (a restart), the workers' terminals keep
// running for the next office to pick up. Nothing may be locked: the workers' last events take the
// office's lock on their way out.
func (f *Floor) shutdown(keep bool) {
	f.meetings.Shutdown()
	f.whiteboard.Flush()
	f.closeChanges()
	f.closeGitHub()
	f.queue.Shutdown()
	f.runs.Close()
	f.workers.Shutdown(keep)
}

// watchFloors keeps the elevator's clone progress up to date, and has the clones the last office
// left running carry on.
func (o *Office) watchFloors() {
	o.building.watchClones(func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.floorsChanged()
	})
	o.building.resumeClones(func(def FloorDef, why string) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.floorsChanged()
		if why != "" {
			log.Printf("agent-office: %s", why)
			o.toastAll("🛗 "+why, "warn")
			return
		}
		if o.openFloor(def) == nil {
			return
		}
		log.Printf("  the %s floor's clone finished (%s)", def.Name, def.Dir)
		o.toastAll("🛗 New floor: "+def.Name+", added by "+def.AddedBy, "info")
	})
}

func floorRepos(o *Office, c *Client, msg Msg) {
	refresh := msg["refresh"] == true
	go func() {
		repos, err := o.building.repoChoices(refresh)
		o.mu.Lock()
		defer o.mu.Unlock()
		reply := protocol.ServerFloorReposMsg{T: "floor.repos", Repos: repos}
		if err != nil {
			why := "Couldn't list your repositories with gh: " + err.Error()
			reply.Repos, reply.Error = []protocol.RepoChoice{}, &why
		}
		o.sendTo(c, reply)
	}()
}

func floorBrowse(o *Office, c *Client, msg Msg) {
	dir := ""
	if s, ok := msg["dir"].(string); ok {
		dir = str(s, 1024)
	}
	fail := func(why string) {
		o.sendTo(c, protocol.FloorFoldersMsg{T: "floor.folders", Dir: dir, Folders: []protocol.FolderEntry{}, Error: &why})
	}
	// It shows what's on the office's machine: admins look, as they pick folders to make floors.
	if !o.meOf(c.accountID).Admin {
		fail("Only admins can look through the folders on this machine")
		return
	}
	floors := o.building.list()
	go func() {
		home, _ := os.UserHomeDir()
		r, err := listFolders(dir, floors, home)
		o.mu.Lock()
		defer o.mu.Unlock()
		if err != nil {
			fail(err.Error())
			return
		}
		o.sendTo(c, r)
	}()
}

func floorAdd(o *Office, c *Client, msg Msg) {
	who, account := c.peer.Name, c.accountID
	repo := str(msg["repo"], 1024)
	added := func(floor, why string) {
		r := protocol.FloorAddedMsg{T: "floor.added", Repo: repo}
		if floor != "" {
			r.Floor = &floor
		}
		if why != "" {
			r.Error = &why
		}
		o.sendTo(c, r)
	}
	// A folder on the office's machine, used as it is: admins pick those, as they pick the workspace folder.
	if isLocalPath(repo) && !o.meOf(account).Admin {
		added("", "Only admins can add a folder on this machine as a floor")
		return
	}
	go func() {
		def, why := o.building.add(repo, who, func(def FloorDef) {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.floorsChanged()
			o.toastAll("🛗 "+who+" is adding a floor for "+def.title()+"…", "info")
		}, account)
		o.mu.Lock()
		defer o.mu.Unlock()
		o.floorsChanged()
		if why != "" {
			added("", why)
			return
		}
		f := o.openFloor(def)
		if f == nil {
			added("", "Added "+def.title()+", but couldn't open its floor — see the office's log")
			return
		}
		log.Printf("  %s added a floor for %s (%s)", who, def.title(), def.Dir)
		o.toastAll("🛗 New floor: "+def.Name+", added by "+who, "info")
		added(f.id, "")
	}()
}

// title is the floor's repository, or its name when it has none.
func (d FloorDef) title() string {
	if d.Repo != "" {
		return d.Repo
	}
	return d.Name
}

func floorCancel(o *Office, c *Client, msg Msg) {
	who, account := c.peer.Name, c.accountID
	admin := o.meOf(account).Admin
	id := str(msg["floor"], 64)
	what := "a floor"
	for _, d := range o.building.pending() {
		if d.ID == id {
			what = d.title()
		}
	}
	if err := o.building.cancel(id, who+" stopped the clone", func(owner string) bool { return admin || owner != "" && owner == account }); err != "" {
		o.warn(c, err)
		return
	}
	o.toastAll("🛗 "+who+" stopped cloning "+what, "info")
}

func floorRemove(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	// Everyone's workers on it stop: admins do it.
	if !o.meOf(c.accountID).Admin {
		o.warn(c, "Only admins can take a floor off the building")
		return
	}
	id := str(msg["floor"], 64)
	def, why := o.building.remove(id, who)
	if why != "" {
		o.warn(c, why)
		return
	}
	log.Printf("  %s took the %s floor off the building (%s stays where it is)", who, def.Name, def.Dir)
	if f := o.floor(id); f != nil {
		o.closeFloor(f, who)
	} else {
		o.floorsChanged()
	}
}
