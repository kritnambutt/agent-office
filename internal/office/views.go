package office

// What someone arriving is sent: the welcome when they come in, and floor.enter when they go to
// another floor (src/server/office/views.ts and the view pieces in src/server/ws/handlers/index.ts).

import (
	"github.com/kritnambutt/agent-office/internal/config"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// floorView is everything on a floor, for whoever just arrived there.
type floorView struct {
	Floor   *string               `json:"floor"`
	Project *protocol.ProjectInfo `json:"project"`
	floorLater
}

func (o *Office) floorView(f *Floor) floorView {
	v := floorView{floorLater: o.floorLater(f)}
	v.Cabinet = o.cabinetView(f)
	if f != nil {
		v.Floor, v.Project = &f.id, &f.project
		v.Workers = f.workers.List()
		v.Queue = f.queue.State()
		v.Issues = board[protocol.GhIssue](f.github.Issues())
		v.Pulls = board[protocol.GhPull](f.github.Pulls())
		v.Plan = f.plan.state()
		v.Meeting = f.meetings.State()
		v.Ball, v.Cars, v.Jukebox, v.Jail = f.toys.court.State(), f.toys.garage.State(), f.toys.jukebox.State(), f.toys.jail.State()
		v.Decor = f.toys.decor.List()
		v.Whiteboard = wbView{Elements: f.whiteboard.Scene(), People: o.drawing(f)}
	}
	return v
}

// roofView is the rooftop bar: nobody works up there, so it has none of a floor's things.
func (o *Office) roofView() floorView {
	v := o.floorView(nil)
	roof := shared.Roof
	v.Floor = &roof
	return v
}

// welcome is what someone coming in is sent (WelcomeMsg).
type welcome struct {
	T     string              `json:"t"`
	You   string              `json:"you"`
	Peers []protocol.PeerInfo `json:"peers"`
	// Floors is every floor of the building, for the elevator.
	Floors      []protocol.FloorInfo      `json:"floors"`
	ProjectsDir protocol.ProjectsDirState `json:"projectsDir"`
	Ice         []config.IceServer        `json:"ice"`
	Chat        []protocol.ChatLine       `json:"chat"`
	Version     string                    `json:"version"`
	Me          protocol.Me               `json:"me"`
	officeLater
	floorView
}

// floorEnter is what someone going to another floor is sent (FloorEnterMsg).
type floorEnter struct {
	T     string              `json:"t"`
	Peers []protocol.PeerInfo `json:"peers"`
	floorView
}
