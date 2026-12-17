package office

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/shared"
)

// droppableBytes is how much may wait to go out to a browser before what can be skipped is
// (someone walking about, a terminal's output): it catches up with the next one.
const droppableBytes = 4 * 1024 * 1024

// Client is one browser in the office: its socket, who it is, and what it's up to.
type Client struct {
	id   string
	conn *websocket.Conn
	peer protocol.PeerInfo
	// accountID is the account it's signed in with; "" means the shared office password.
	accountID string
	// admin is whether this person was last told they're an admin (see me).
	admin bool
	// out is set once they're signed out while connected: whatever they still send is dropped.
	out bool
	// throttles is when each rate-limited thing they do was last let through, by name.
	throttles map[string]time.Time
	emotes    emoteBucket
	// alive is cleared at each heartbeat ping and set again by the pong; still clear at the next one means gone.
	alive bool
	// overview is whether they have the building overview open (overview.go).
	overview bool
	// The workers whose terminals they have open; when they last said they're typing in each; and
	// the ones whose output they fell behind on, to send afresh once they catch up.
	attached map[string]bool
	// afterArrive is what to tell the floor they just left once they've arrived on the next (toys.go).
	afterArrive []func()
	// drawing: they have their floor's whiteboard open (whiteboard.go).
	drawing bool
	// cabinet is their game at the floor's arcade cabinet (cabinet.go).
	cabinet  cabinetSeat
	typingAt map[string]time.Time
	stale    map[string]bool

	box outbox
}

// outbox is what's waiting to go out on a client's socket, in order. The office never waits on a
// slow browser: it queues, and a writer of the client's own sends.
type outbox struct {
	mu      sync.Mutex
	queue   [][]byte
	bytes   int
	wake    chan struct{}
	closed  bool
	closing *closeFrame
}

type closeFrame struct {
	code   websocket.StatusCode
	reason string
}

func newClient(id string, conn *websocket.Conn, accountID string, admin bool, peer protocol.PeerInfo) *Client {
	return &Client{
		id: id, conn: conn, accountID: accountID, admin: admin, peer: peer, alive: true,
		throttles: map[string]time.Time{},
		attached:  map[string]bool{}, typingAt: map[string]time.Time{}, stale: map[string]bool{},
		// A little more lenient than the page's own, so emotes it let through aren't dropped for arriving bunched up.
		emotes: emoteBucket{every: shared.EmoteEvery * 0.8, tokens: shared.EmoteBurst},
		box:    outbox{wake: make(chan struct{}, 1)},
	}
}

// send queues a frame; droppable ones are skipped while too much is waiting already.
func (c *Client) send(frame []byte, droppable bool) {
	b := &c.box
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.closing != nil || droppable && b.bytes > droppableBytes {
		return
	}
	b.queue = append(b.queue, frame)
	b.bytes += len(frame)
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// waiting is how much is queued to go out.
func (b *outbox) waiting() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bytes
}

// close sends what's queued, then closes the socket with code and reason.
func (c *Client) close(code websocket.StatusCode, reason string) {
	b := &c.box
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closing == nil {
		b.closing = &closeFrame{code, reason}
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// write sends what's queued until the socket closes.
func (c *Client) write(ctx context.Context) {
	b := &c.box
	for {
		b.mu.Lock()
		queue, closing := b.queue, b.closing
		b.queue = nil
		b.mu.Unlock()
		for _, frame := range queue {
			wctx, cancel := context.WithTimeout(ctx, time.Minute)
			err := c.conn.Write(wctx, websocket.MessageText, frame)
			cancel()
			b.mu.Lock()
			b.bytes -= len(frame)
			b.mu.Unlock()
			if err != nil {
				c.conn.CloseNow()
				return
			}
		}
		if closing != nil {
			c.conn.Close(closing.code, closing.reason)
			return
		}
		select {
		case <-b.wake:
		case <-ctx.Done():
			return
		}
	}
}

// throttle says whether key may go through for c now, at most once every d: when it may, that's
// now the last time it did. Put it last in a check, so nothing else can still turn the request away after.
func (c *Client) throttle(key string, d time.Duration, now time.Time) bool {
	if now.Sub(c.throttles[key]) < d {
		return false
	}
	c.throttles[key] = now
	return true
}

// emoteBucket is the emote rate limit (EmoteBucket in src/shared/emotes.ts): a few in a row, then one every `every` ms.
type emoteBucket struct {
	every  float64
	tokens float64
	at     float64
}

func (e *emoteBucket) take(now float64) bool {
	e.tokens = min(shared.EmoteBurst, e.tokens+(now-e.at)/e.every)
	e.at = now
	if e.tokens < 1 {
		return false
	}
	e.tokens--
	return true
}

// encode is JSON.stringify: no HTML escaping, and no newline at the end.
func encode(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// cabinetSeat is someone at the arcade cabinet on their floor, playing game (see arcade.Arcade);
// frame is it as it looks now.
type cabinetSeat struct {
	playing bool
	game    string
	frame   *protocol.CabinetFrame
}
