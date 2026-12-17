// Package chrome runs the office's own browser and talks to it: a Chrome (or Edge, Brave,
// Chromium) on a profile of its own under the office's data folder, driven over the Chrome DevTools
// Protocol. Workers' web tools open their tabs in it (internal/webtools), and the harness shows it.
//
// It is the way Antigravity drives its browser: a real Chrome found on the machine, a profile path
// and a DevTools port. Since Chrome 136 a browser on the person's everyday profile can't be driven
// this way at all, so the office's browser always has its own profile; cookies from the person's own
// browser are copied into it when they choose.
package chrome

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/coder/websocket"
)

// Event is something the browser says on its own, such as a page that finished loading.
type Event struct {
	Method  string
	Session string
	Params  json.RawMessage
}

// Conn is one DevTools connection to the browser, its tabs reached through flat sessions.
type Conn struct {
	ws *websocket.Conn

	mu        sync.Mutex
	next      int64
	pending   map[int64]chan message
	listeners map[int]func(Event)
	nextL     int
	err       error
	done      chan struct{}
}

type message struct {
	ID      int64           `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Session string          `json:"sessionId,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// ErrClosed is a call on a connection that has gone.
var ErrClosed = errors.New("the browser connection closed")

// Dial connects to the browser's DevTools WebSocket.
func Dial(ctx context.Context, wsURL string) (*Conn, error) {
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(256 << 20) // a full-page screenshot is big
	c := &Conn{ws: ws, pending: map[int64]chan message{}, listeners: map[int]func(Event){}, done: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *Conn) read() {
	var err error
	for {
		var data []byte
		_, data, err = c.ws.Read(context.Background())
		if err != nil {
			break
		}
		var m message
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		c.mu.Lock()
		if m.ID != 0 {
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		ls := make([]func(Event), 0, len(c.listeners))
		for _, l := range c.listeners {
			ls = append(ls, l)
		}
		c.mu.Unlock()
		for _, l := range ls {
			l(Event{m.Method, m.Session, m.Params})
		}
	}
	c.mu.Lock()
	c.err = err
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.done)
}

// Done is closed when the connection goes.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Close closes the connection; the browser goes on.
func (c *Conn) Close() error { return c.ws.Close(websocket.StatusNormalClosure, "") }

// On calls f with every event until the returned func is called.
func (c *Conn) On(f func(Event)) (off func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextL++
	id := c.nextL
	c.listeners[id] = f
	return func() {
		c.mu.Lock()
		delete(c.listeners, id)
		c.mu.Unlock()
	}
}

// Call runs a DevTools method, in a tab's session or ("") on the browser, and reads its result into
// out (which may be nil).
func (c *Conn) Call(ctx context.Context, session, method string, params, out any) error {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	if c.err != nil || isClosed(c.done) {
		c.mu.Unlock()
		return ErrClosed
	}
	c.next++
	id := c.next
	c.pending[id] = ch
	c.mu.Unlock()
	b, _ := json.Marshal(message{ID: id, Method: method, Session: session, Params: raw})
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return ErrClosed
		}
		if m.Error != nil {
			return fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		if out != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func isClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
