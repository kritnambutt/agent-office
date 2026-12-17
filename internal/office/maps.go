package office

// The building's map (the office, the castle or the space station), picked in ⚙️ Settings by anyone
// and kept in map.json; everyone's on the same one (src/server/maps.ts). Where people can sit on
// it, and whether workers sent home on it are kept (the castle's dungeon, the station's airlock).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

func init() {
	handle(map[string]handler{
		"map.set": mapSet,
		"sit":     sit,
	})
}

const officeMap = "office"

// mapDef is one map there is to pick (Maps in internal/shared).
type mapDef struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Icon  string         `json:"icon"`
	Style string         `json:"style"`
	Keeps bool           `json:"keeps"`
	Seats map[string]int `json:"seats"`
}

var (
	mapDefs = func() []mapDef {
		var m []mapDef
		if err := json.Unmarshal([]byte(shared.Maps), &m); err != nil {
			panic(err)
		}
		return m
	}()
	officeSeating = func() map[string][2]any {
		var m map[string][2]any
		if err := json.Unmarshal([]byte(shared.OfficeSeating), &m); err != nil {
			panic(err)
		}
		return m
	}()
	seatKey = regexp.MustCompile(`^([A-Za-z0-9_-]+):(\d+)$`)
)

func mapByID(id string) *mapDef {
	for i := range mapDefs {
		if mapDefs[i].ID == id {
			return &mapDefs[i]
		}
	}
	return nil
}

type savedMap struct {
	Pick string  `json:"pick,omitempty"`
	By   string  `json:"by,omitempty"`
	At   float64 `json:"at,omitempty"`
}

// buildingMap is the map everyone's on; o.mu guards it.
type buildingMap struct {
	file  string
	saved *savedMap
}

func openMap(dataDir string) *buildingMap {
	m := &buildingMap{file: filepath.Join(dataDir, "map.json")}
	b, err := os.ReadFile(m.file)
	if err != nil {
		return m
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		return m
	}
	if pick, ok := raw["pick"].(string); ok {
		s := &savedMap{Pick: pick, By: "someone"}
		if by, ok := raw["by"].(string); ok {
			s.By = by
		}
		if at, ok := raw["at"].(float64); ok {
			s.At = at
		}
		m.saved = s
	}
	return m
}

// pick is the map everyone's on: the one picked, while it's there to be had.
func (m *buildingMap) pick() string {
	if m.saved != nil && mapByID(m.saved.Pick) != nil {
		return m.saved.Pick
	}
	return officeMap
}

func (m *buildingMap) plan() *mapDef { return mapByID(m.pick()) }

func (m *buildingMap) state() protocol.MapState {
	s := protocol.MapState{Pick: m.pick(), Custom: []protocol.CustomMap{}}
	if m.saved != nil && m.saved.Pick == s.Pick {
		by, at := m.saved.By, m.saved.At
		s.By, s.At = &by, &at
	}
	return s
}

func (m *buildingMap) set(pick, by string) bool {
	if mapByID(pick) == nil {
		return false
	}
	m.saved = &savedMap{Pick: pick, By: by, At: float64(time.Now().UnixMilli())}
	b, _ := json.MarshalIndent(m.saved, "", "  ")
	_ = os.WriteFile(m.file, b, 0o600)
	return true
}

// locksUp is whether workers sent home on the building's map are kept.
func (o *Office) locksUp() bool { return o.maps.plan().Keeps }

// seatHere is whether key names a place someone can sit on from where they are: up on the roof,
// or down on a floor (seatHereOn in src/shared/maps).
func (o *Office) seatHere(key string, onRoof bool) bool {
	m := seatKey.FindStringSubmatch(key)
	if m == nil {
		return false
	}
	i, err := strconv.Atoi(m[2])
	if err != nil {
		return false
	}
	plan := o.maps.plan()
	if plan.Style == "office" || onRoof {
		seat, ok := officeSeating[m[1]]
		if !ok {
			return false
		}
		places, _ := seat[0].(float64)
		roof, _ := seat[1].(bool)
		return i < int(places) && roof == onRoof
	}
	places, ok := plan.Seats[m[1]]
	return ok && i < places
}

func mapSet(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	was := o.maps.pick()
	pick, given := msg["map"]
	if !given || !o.maps.set(str(pick, 64), who) {
		if given {
			o.warn(c, "There’s no map by that name, or it won’t load: see ⚙️ Settings")
		}
		return
	}
	o.mapNews(was, who)
}

// mapNews tells everyone about the map, after a pick. When the map everyone's on changed, everyone's
// off their seats.
func (o *Office) mapNews(was, who string) {
	now := o.maps.pick()
	if now != was {
		for _, other := range o.clients {
			other.peer.Seat = nil
		}
	}
	o.broadcast(protocol.MapMsg{T: "map", State: o.maps.state()}, "", false)
	if now == was {
		return
	}
	plan := o.maps.plan()
	o.toastAll(who+" changed the building's map to "+plan.Icon+" "+plan.Name, "info")
}

// sit is someone sitting down (or getting up): everyone sees it, and anyone who comes in later
// finds them sitting. Only on a seat where they are.
func sit(o *Office, c *Client, msg Msg) {
	key := str(msg["seat"], 40)
	onRoof := c.peer.Floor != nil && *c.peer.Floor == shared.Roof
	var seat *string
	if o.seatHere(key, onRoof) {
		seat = &key
	}
	if (seat == nil && c.peer.Seat == nil) || (seat != nil && c.peer.Seat != nil && *seat == *c.peer.Seat) {
		return
	}
	// Somebody on the floor got there first (not yourself, on a connection that hasn't timed out
	// yet after a reconnect).
	if seat != nil {
		for _, other := range o.clients {
			same := other.peer.Name == c.peer.Name || (other.accountID != "" && other.accountID == c.accountID)
			if other != c && !same && other.peer.Seat != nil && *other.peer.Seat == key && samePtr(other.peer.Floor, c.peer.Floor) {
				o.sendTo(c, protocol.SitRefusedMsg{T: "sit.refused", Seat: key, By: other.peer.Name})
				return
			}
		}
	}
	c.peer.Seat = seat
	o.broadcast(protocol.PeerUpdateMsg{T: "peer.update", Peer: c.peer}, c.id, false)
}

func samePtr(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
