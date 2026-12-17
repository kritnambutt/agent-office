package office

// The arcade cabinet on every floor: who's playing it, the game on its screen, and the building's
// high scores (src/server/ws/handlers/cabinet.ts). The office follows every game itself (internal/arcade).

import (
	"strconv"
	"time"

	"github.com/kritnambutt/agent-office/internal/arcade"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{
		"cabinet.play":  cabinetPlay,
		"cabinet.leave": func(o *Office, c *Client, _ Msg) { o.stopPlaying(c, o.floorOf(c)) },
		"cabinet.frame": cabinetFrame,
	})
}

// openArcade is the building's arcade: its high-score table goes up on every floor's cabinet, and
// a game that takes first place is cheered on the floor it was played on.
func (o *Office) openArcade(dataDir string) *arcade.Arcade {
	return arcade.New(arcade.OpenHighScores(dataDir), func(first *protocol.HighScore, floor string) {
		o.mu.Lock()
		defer o.mu.Unlock()
		for _, f := range o.floors {
			o.cabinetChanged(f)
		}
		if f := o.floor(floor); first != nil && f != nil {
			o.toastFloor(f, "🏆 "+first.Name+" set a new arcade high score: "+scoreText(first.Score), "info")
		}
	})
}

// scoreText is a score as the cabinet shows it: 12,400.
func scoreText(n float64) string {
	s := strconv.FormatInt(int64(n), 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// cabinetPlayer is who's playing the cabinet on floor f.
func (o *Office) cabinetPlayer(f *Floor) *Client {
	for _, c := range o.clients {
		if c.cabinet.playing && o.floorOf(c) == f {
			return c
		}
	}
	return nil
}

func (o *Office) cabinetState(f *Floor) protocol.CabinetState {
	s := protocol.CabinetState{Scores: o.arcade.Top()}
	if p := o.cabinetPlayer(f); f != nil && p != nil {
		s.Player = &protocol.CabinetStatePlayer{Id: p.id, Name: p.peer.Name, Game: p.cabinet.game}
	}
	return s
}

// cabinetView is who's at floor f's cabinet, the high scores, and the game on its screen as its
// player last sent it.
func (o *Office) cabinetView(f *Floor) protocol.CabinetView {
	s := o.cabinetState(f)
	v := protocol.CabinetView{Scores: s.Scores}
	if s.Player != nil {
		v.Player = &protocol.CabinetViewPlayer{Id: s.Player.Id, Name: s.Player.Name, Game: s.Player.Game}
		v.Frame = o.cabinetPlayer(f).cabinet.frame
	}
	return v
}

func (o *Office) cabinetChanged(f *Floor) {
	if f != nil {
		o.toFloor(f, protocol.CabinetMsg{T: "cabinet", State: o.cabinetState(f)}, false)
	}
}

// stopPlaying: c stepped away from the cabinet on floor f (or left the floor, or the office). Their
// game waits, with its score so far up for the table.
func (o *Office) stopPlaying(c *Client, f *Floor) {
	p := &c.cabinet
	if !p.playing {
		return
	}
	if f != nil {
		o.arcade.Leave(p.game, f.id)
	}
	*p = cabinetSeat{}
	o.cabinetChanged(f)
}

func cabinetPlay(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	p := &c.cabinet
	want, _ := msg["game"].(string)
	if f == nil || (p.playing && msg["game"] != nil && want == p.game) {
		return
	}
	if at := o.cabinetPlayer(f); at != nil && at != c {
		o.warn(c, at.peer.Name+" is on the arcade — press E there to watch")
		o.sendTo(c, protocol.CabinetMsg{T: "cabinet", State: o.cabinetState(f)})
		return
	}
	// Already at it: that game's over, and this is the next one.
	if p.playing {
		o.arcade.Leave(p.game, f.id)
	}
	owner := "name:" + who
	if c.accountID != "" {
		owner = "account:" + c.accountID
	}
	p.game = o.arcade.Start(arcade.Player{Owner: owner, Name: who, Color: c.peer.Color, Connection: c.id}, msg["game"])
	if p.game != want && !o.arcade.Counts(p.game) {
		o.warn(c, "🕹️ That's a lot of new games in a row, so this one won't go on the high-score table")
	}
	p.playing, p.frame = true, nil
	o.cabinetChanged(f)
}

func cabinetFrame(o *Office, c *Client, msg Msg) {
	f := o.floorOf(c)
	frame, ok := arcade.CheckFrame(msg["frame"])
	p := &c.cabinet
	if !p.playing || f == nil || !ok {
		return
	}
	// Every frame counts towards the score, even one that comes too soon after the last to pass on.
	if o.arcade.Frame(p.game, frame, f.id) == arcade.Void {
		o.warn(c, "🕹️ The office couldn't follow this game, so its score won't go on the high-score table")
	}
	p.frame = &frame
	if !c.throttle("cabinet.frame", 40*time.Millisecond, time.Now()) {
		return
	}
	o.toNeighbors(c, protocol.ServerCabinetFrameMsg{T: "cabinet.frame", Frame: frame}, true)
}
