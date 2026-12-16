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
	seats         = map[string]Seat{}
	stationAgents = map[string]stationAgent{}
)

func init() {
	var list []Seat
	if err := json.Unmarshal([]byte(shared.Seats), &list); err != nil {
		panic(fmt.Sprint("shared.Seats: ", err))
	}
	for _, s := range list {
		seats[s.ID] = s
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
