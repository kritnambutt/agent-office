package code

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"sync"
)

// conn is JSON-RPC 2.0 to a language server over its stdin and stdout, each message after a
// Content-Length header (the LSP base protocol).
type conn struct {
	w  io.Writer
	wm sync.Mutex

	mu      sync.Mutex
	next    int64
	waiting map[int64]chan reply
	closed  error

	// notify gets the server's notifications, and request its requests (the answer is what it
	// returns); both run on the reading goroutine, so they mustn't block.
	notify  func(method string, params json.RawMessage)
	request func(method string, params json.RawMessage) (any, *rpcError)
}

type message struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  string           `json:"method,omitempty"`
	Params  json.RawMessage  `json:"params,omitempty"`
	Result  json.RawMessage  `json:"result,omitempty"`
	Error   *rpcError        `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

type reply struct {
	result json.RawMessage
	err    error
}

var errClosed = errors.New("the language server stopped")

// read takes messages off r until it ends, then fails every call still waiting.
func (c *conn) read(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	tp := textproto.NewReader(br)
	var err error
	for {
		var h textproto.MIMEHeader
		if h, err = tp.ReadMIMEHeader(); err != nil {
			break
		}
		n, perr := strconv.Atoi(h.Get("Content-Length"))
		if perr != nil || n < 0 || n > 256<<20 {
			err = fmt.Errorf("bad Content-Length %q", h.Get("Content-Length"))
			break
		}
		body := make([]byte, n)
		if _, err = io.ReadFull(br, body); err != nil {
			break
		}
		var m message
		if json.Unmarshal(body, &m) != nil {
			continue
		}
		c.handle(m)
	}
	c.mu.Lock()
	c.closed = errClosed
	waiting := c.waiting
	c.waiting = nil
	c.mu.Unlock()
	for _, ch := range waiting {
		ch <- reply{err: errClosed}
	}
}

func (c *conn) handle(m message) {
	switch {
	case m.Method != "" && m.ID != nil:
		var result any
		var rerr *rpcError
		if c.request != nil {
			result, rerr = c.request(m.Method, m.Params)
		} else {
			rerr = &rpcError{Code: -32601, Message: "method not found"}
		}
		out := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		if rerr != nil {
			out["error"] = rerr
		} else {
			out["result"] = result
		}
		_ = c.send(out)
	case m.Method != "":
		if c.notify != nil {
			c.notify(m.Method, m.Params)
		}
	case m.ID != nil:
		id, err := strconv.ParseInt(string(*m.ID), 10, 64)
		if err != nil {
			return
		}
		c.mu.Lock()
		ch := c.waiting[id]
		delete(c.waiting, id)
		c.mu.Unlock()
		if ch == nil {
			return
		}
		if m.Error != nil {
			ch <- reply{err: m.Error}
		} else {
			ch <- reply{result: m.Result}
		}
	}
}

func (c *conn) send(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wm.Lock()
	defer c.wm.Unlock()
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = c.w.Write(body)
	return err
}

// call sends a request and waits for its answer, which goes into result (unless that's nil).
func (c *conn) call(ctx context.Context, method string, params, result any) error {
	c.mu.Lock()
	if c.closed != nil {
		c.mu.Unlock()
		return c.closed
	}
	if c.waiting == nil {
		c.waiting = map[int64]chan reply{}
	}
	c.next++
	id := c.next
	ch := make(chan reply, 1)
	c.waiting[id] = ch
	c.mu.Unlock()
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.forget(id)
		return err
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if result == nil || len(r.result) == 0 {
			return nil
		}
		return json.Unmarshal(r.result, result)
	case <-ctx.Done():
		c.forget(id)
		_ = c.notifyServer("$/cancelRequest", map[string]any{"id": id})
		return ctx.Err()
	}
}

func (c *conn) forget(id int64) {
	c.mu.Lock()
	delete(c.waiting, id)
	c.mu.Unlock()
}

func (c *conn) notifyServer(method string, params any) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}
