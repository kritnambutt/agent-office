package office

// People in the office: walking about, emotes, their name and look, what they have open, voice and
// screen sharing, and chat (src/server/ws/handlers/presence.ts). Sitting down, carrying issue cards
// and the rooftop's drinks and games come with the 3D office's own things.

import (
	"slices"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

func init() {
	handle(map[string]handler{
		"move":    move,
		"emote":   emote,
		"profile": profile,
		"voice":   voice,
		"rtc":     rtc,
		"chat":    chat,
		"doing":   doing,
		"ping":    ping,
	})
}

func move(o *Office, c *Client, msg Msg) {
	p := &c.peer
	p.X, p.Y, p.Z, p.RotY, p.Moving = num(msg["x"]), num(msg["y"]), num(msg["z"]), num(msg["rotY"]), truthy(msg["moving"])
	o.toNeighbors(c, protocol.PeerMoveMsg{T: "peer.move", Id: c.id, X: p.X, Y: p.Y, Z: p.Z, RotY: p.RotY, Moving: p.Moving}, true)
}

func emote(o *Office, c *Client, msg Msg) {
	e, ok := msg["emote"].(string)
	if ok && slices.Contains(shared.Emotes, e) && c.emotes.take(float64(time.Now().UnixMilli())) {
		o.toNeighbors(c, protocol.PeerEmoteMsg{T: "peer.emote", Id: c.id, Emote: protocol.EmoteId(e)}, true)
	}
}

func profile(o *Office, c *Client, msg Msg) {
	if name := jsTrim(str(msg["name"], 24)); name != "" && c.accountID == "" {
		c.peer.Name = name
	}
	if isColor(msg["color"]) {
		c.peer.Color = msg["color"].(string)
	}
	c.peer.Look = sanitizeLook(msg["look"], c.peer.Look)
	o.broadcast(protocol.PeerUpdateMsg{T: "peer.update", Peer: c.peer}, "", false)
}

func voice(o *Office, c *Client, msg Msg) {
	c.peer.Voice, c.peer.Muted, c.peer.Sharing = truthy(msg["voice"]), truthy(msg["muted"]), truthy(msg["sharing"])
	o.broadcast(protocol.PeerUpdateMsg{T: "peer.update", Peer: c.peer}, "", false)
}

type rtcMsg struct {
	T    string `json:"t"`
	From string `json:"from"`
	Data any    `json:"data,omitempty"`
}

// rtc passes WebRTC signalling (offers, answers, candidates) on to the one person it's for.
func rtc(o *Office, c *Client, msg Msg) {
	to := str(msg["to"], 32)
	for _, t := range o.clients {
		if t.id == to {
			o.sendTo(t, rtcMsg{"rtc", c.id, msg["data"]})
			return
		}
	}
}

type chatMsg struct {
	T string `json:"t"`
	protocol.ChatLine
}

func chat(o *Office, c *Client, msg Msg) {
	text := jsTrim(str(msg["text"], 500))
	if text == "" {
		return
	}
	line := protocol.ChatLine{From: c.id, Name: c.peer.Name, Color: c.peer.Color, Text: text, At: nowMs()}
	if c.accountID != "" {
		yes := true
		line.Account = &yes
	}
	o.chat.add(line)
	o.broadcast(chatMsg{"chat", line}, "", false)
}

func doing(o *Office, c *Client, msg Msg) {
	var what *string
	if w := jsTrim(str(msg["what"], 60)); w != "" {
		what = &w
	}
	var reading *bool
	if msg["reading"] == true {
		yes := true
		reading = &yes
	}
	same := func(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	if same(what, c.peer.Doing) && (reading == nil) == (c.peer.Reading == nil) {
		return
	}
	c.peer.Doing, c.peer.Reading = what, reading
	o.broadcast(protocol.PeerUpdateMsg{T: "peer.update", Peer: c.peer}, "", false)
}

type pongMsg struct {
	T   string  `json:"t"`
	At  float64 `json:"at"`
	Now float64 `json:"now"`
}

func ping(o *Office, c *Client, msg Msg) {
	o.sendTo(c, pongMsg{"pong", num(msg["at"]), nowMs()})
}
