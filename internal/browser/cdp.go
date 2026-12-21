package browser

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
)

// cdpConn is one Chrome DevTools Protocol connection to the browser, with the
// pages reached through flattened sessions (Target.attachToTarget, flatten).
type cdpConn struct {
	wire   wire
	nextID atomic.Int64

	mu        sync.Mutex
	pending   map[int64]chan cdpReply
	listeners map[int64]func(cdpEvent)
	nextL     int64
	err       error

	done chan struct{}
}

// wire carries the messages: a WebSocket to a browser GodCLI started, or a channel of the
// extension in the person's own Chrome (bridge.go).
type wire interface {
	read() ([]byte, error)
	write(ctx context.Context, data []byte) error
	close()
}

type wsWire struct{ ws *websocket.Conn }

func (w wsWire) read() ([]byte, error) {
	_, data, err := w.ws.Read(context.Background())
	return data, err
}

func (w wsWire) write(ctx context.Context, data []byte) error {
	return w.ws.Write(ctx, websocket.MessageText, data)
}

func (w wsWire) close() { _ = w.ws.Close(websocket.StatusNormalClosure, "") }

type cdpReply struct {
	result json.RawMessage
	err    error
}

type cdpEvent struct {
	Method    string
	SessionID string
	Params    json.RawMessage
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string { return e.Message }

// errClosed is a call on a browser that has gone away.
var errClosed = errors.New("the browser closed")

// maxMessage bounds one message from the browser (a screenshot is the largest).
const maxMessage = 64 << 20

func dialCDP(ctx context.Context, url string) (*cdpConn, error) {
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(maxMessage)
	return newCDP(wsWire{ws}), nil
}

func newCDP(w wire) *cdpConn {
	c := &cdpConn{wire: w, pending: map[int64]chan cdpReply{}, listeners: map[int64]func(cdpEvent){}, done: make(chan struct{})}
	go c.readLoop()
	return c
}

func (c *cdpConn) readLoop() {
	var err error
	for {
		var data []byte
		data, err = c.wire.read()
		if err != nil {
			break
		}
		var msg struct {
			ID        int64           `json:"id"`
			Method    string          `json:"method"`
			SessionID string          `json:"sessionId"`
			Params    json.RawMessage `json:"params"`
			Result    json.RawMessage `json:"result"`
			Error     *cdpError       `json:"error"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.ID != 0 {
			c.mu.Lock()
			ch := c.pending[msg.ID]
			delete(c.pending, msg.ID)
			c.mu.Unlock()
			if ch != nil {
				r := cdpReply{result: msg.Result}
				if msg.Error != nil {
					r.err = msg.Error
				}
				ch <- r
			}
			continue
		}
		if msg.Method != "" {
			c.mu.Lock()
			ls := make([]func(cdpEvent), 0, len(c.listeners))
			for _, l := range c.listeners {
				ls = append(ls, l)
			}
			c.mu.Unlock()
			ev := cdpEvent{Method: msg.Method, SessionID: msg.SessionID, Params: msg.Params}
			for _, l := range ls {
				l(ev)
			}
		}
	}
	c.mu.Lock()
	c.err = errClosed
	for id, ch := range c.pending {
		ch <- cdpReply{err: errClosed}
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.done)
}

// on calls fn for every event, on the reading goroutine: fn must not wait on a call.
func (c *cdpConn) on(fn func(cdpEvent)) (remove func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextL++
	id := c.nextL
	c.listeners[id] = fn
	return func() {
		c.mu.Lock()
		delete(c.listeners, id)
		c.mu.Unlock()
	}
}

// call sends a command (to a page when sessionID is set) and decodes its result into out.
func (c *cdpConn) call(ctx context.Context, sessionID, method string, params, out any) error {
	id := c.nextID.Add(1)
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if sessionID != "" {
		msg["sessionId"] = sessionID
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	ch := make(chan cdpReply, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return c.err
	}
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.wire.write(ctx, data); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errClosed
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if out != nil && len(r.result) > 0 {
			return json.Unmarshal(r.result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *cdpConn) close() { c.wire.close() }
