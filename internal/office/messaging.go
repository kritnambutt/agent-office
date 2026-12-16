package office

// Sending to the browsers in the office: one, everyone, a floor, or someone's neighbors
// (src/server/office/messaging.ts).

import "github.com/kritnambutt/agent-office/internal/protocol"

func (o *Office) sendTo(c *Client, msg any) { c.send(encode(msg), false) }

// broadcast is to everyone but except; droppable messages skip anyone who has fallen behind.
func (o *Office) broadcast(msg any, except string, droppable bool) {
	frame := encode(msg)
	for _, c := range o.clients {
		if c.id != except {
			c.send(frame, droppable)
		}
	}
}

// toFloor is to everyone on one floor.
func (o *Office) toFloor(floor *Floor, msg any, droppable bool) {
	frame := encode(msg)
	for _, c := range o.clients {
		if c.peer.Floor != nil && *c.peer.Floor == floor.id {
			c.send(frame, droppable)
		}
	}
}

// toNeighbors is to everyone else on the same floor as c: nobody on another floor can see them.
func (o *Office) toNeighbors(c *Client, msg any, droppable bool) {
	if c.peer.Floor == nil {
		return
	}
	frame := encode(msg)
	for _, n := range o.clients {
		if n.id != c.id && n.peer.Floor != nil && *n.peer.Floor == *c.peer.Floor {
			n.send(frame, droppable)
		}
	}
}

type toast struct {
	T     string `json:"t"`
	Text  string `json:"text"`
	Level string `json:"level"`
}

// warn tells just this person why their request didn't happen; nothing when there's no error.
func (o *Office) warn(c *Client, err string) {
	if err != "" {
		o.sendTo(c, toast{"toast", err, "warn"})
	}
}

func (o *Office) toastFloor(f *Floor, text, level string) {
	o.toFloor(f, toast{"toast", text, level}, false)
}

func (o *Office) toastAll(text, level string) { o.broadcast(toast{"toast", text, level}, "", false) }

// peers is everyone in the office, in the order they came in.
func (o *Office) peers() []protocol.PeerInfo {
	out := make([]protocol.PeerInfo, 0, len(o.clients))
	for _, c := range o.clients {
		out = append(out, c.peer)
	}
	return out
}
