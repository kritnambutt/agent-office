package workers

import (
	"encoding/json"
	"fmt"

	"github.com/kritnambutt/agent-office/internal/shared"
)

// Seat is somewhere a worker can be hired (DeskDef in src/shared/layout.ts).
type Seat struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Station string `json:"station"`
	Room    bool   `json:"room"`
	Beanbag bool   `json:"beanbag"`
	Wing    int    `json:"wing"`
}

// built says whether the seat is there on a floor built out wing rows (deskBuilt).
func (s Seat) built(wing int) bool { return s.Wing == 0 || s.Wing <= wing }

type stationAgent struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

var (
	seats = map[string]Seat{}
	// seatOrder is where a worker is hired next: the desks, the back office's, then the bean bags
	// (SEATS in src/shared/layout.ts).
	seatOrder     []Seat
	stationAgents = map[string]stationAgent{}
)

func init() {
	var list []Seat
	if err := json.Unmarshal([]byte(shared.Seats), &list); err != nil {
		panic(fmt.Sprint("shared.Seats: ", err))
	}
	for _, s := range list {
		seats[s.ID] = s
		if s.Station == "" && !s.Room {
			seatOrder = append(seatOrder, s)
		}
	}
	if err := json.Unmarshal([]byte(shared.StationAgents), &stationAgents); err != nil {
		panic(fmt.Sprint("shared.StationAgents: ", err))
	}
}

// SeatByID is the seat with that id.
func SeatByID(id string) (Seat, bool) {
	s, ok := seats[id]
	return s, ok
}

// NextFreeSeat is the first seat nobody's taken on a floor built out wing rows (nextFreeSeat).
func NextFreeSeat(taken func(string) bool, wing int) (Seat, bool) {
	for _, s := range seatOrder {
		if !taken(s.ID) && s.built(wing) {
			return s, true
		}
	}
	return Seat{}, false
}

// SeatCount is how many seats a floor has for its workers, built out or not (SEATS).
func SeatCount() int { return len(seatOrder) }

// StationAgentName is the name of the agent standing by a board ("PR agent").
func StationAgentName(station string) string { return stationAgents[station].Name }

// WingSeats is the desks a row of the back office brings, row from 1 (rowDesks).
func WingSeats(row int) []Seat {
	var out []Seat
	for _, s := range seatOrder {
		if s.Wing == row {
			out = append(out, s)
		}
	}
	return out
}
