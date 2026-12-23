package browser

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/giorgiomanieri/godcli/internal/chromeext"
)

// Bridge is the connection of GodCLI's extension in the person's own Chrome. Each session
// opened there has a channel of its own on it, which carries the same DevTools commands a
// browser started by GodCLI gets.
type Bridge struct {
	mu    sync.Mutex
	ws    *websocket.Conn
	chans map[string]*bridgeChannel

	// OnWindows is told the windows open in Chrome, OnGone that the extension left. Both are
	// set before the server starts.
	OnWindows func(open []int)
	OnGone    func()
}

// ErrNoChrome says the extension is not there.
var ErrNoChrome = errf(http.StatusConflict, "CHROME_NOT_CONNECTED", "GodCLI's extension did not connect: it is not installed in the user's Chrome (GodCLI's Settings, Browser), or it is turned off there (Chrome's Developer mode must stay on)")

// errTaken: another Chrome (or another profile of it) is connected already.
var errTaken = errors.New("another Chrome is connected")

type bridgeMessage struct {
	Ch     string          `json:"ch,omitempty"`
	Msg    json.RawMessage `json:"msg,omitempty"`
	Open   bool            `json:"open,omitempty"`
	Owner  string          `json:"owner,omitempty"`
	Close  bool            `json:"close,omitempty"`
	Closed bool            `json:"closed,omitempty"`
	Done   string          `json:"done,omitempty"`
	Ping   bool            `json:"ping,omitempty"`
	// Windows is what is open in Chrome; an empty list says nothing is.
	Windows *[]int `json:"windows,omitempty"`
}

// Connected reports whether the extension is there.
func (b *Bridge) Connected() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ws != nil
}

// Serve checks who is at the other end of ws and relays the sessions until it closes.
func (b *Bridge) Serve(ctx context.Context, ws *websocket.Conn, token string) error {
	ws.SetReadLimit(maxMessage)
	if err := Greet(ctx, ws, token); err != nil {
		return err
	}
	b.mu.Lock()
	if b.ws != nil {
		b.mu.Unlock()
		return errTaken
	}
	b.ws, b.chans = ws, map[string]*bridgeChannel{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		chans := b.chans
		b.ws, b.chans = nil, nil
		b.mu.Unlock()
		for _, c := range chans {
			c.end()
		}
		if b.OnGone != nil {
			b.OnGone()
		}
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		// Chrome stops an extension that stays silent for 30 s, and a Chrome gone without
		// a word is noticed.
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if b.write(ctx, bridgeMessage{Ping: true}) != nil {
					cancel()
					return
				}
			}
		}
	}()
	for {
		rctx, stop := context.WithTimeout(ctx, 60*time.Second)
		_, data, err := ws.Read(rctx)
		stop()
		if err != nil {
			return err
		}
		var m bridgeMessage
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.Windows != nil && b.OnWindows != nil {
			b.OnWindows(*m.Windows)
		}
		if m.Ch == "" {
			continue
		}
		b.mu.Lock()
		c := b.chans[m.Ch]
		if m.Closed {
			delete(b.chans, m.Ch)
		}
		b.mu.Unlock()
		switch {
		case c == nil:
		case m.Closed:
			c.end()
		default:
			select {
			case c.in <- m.Msg:
			case <-c.done:
			}
		}
	}
}

// Greet has each side of an extension's connection prove it knows the secret of its folder.
func Greet(ctx context.Context, ws *websocket.Conn, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	read := func(v any) error {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, v)
	}
	var hello struct{ Nonce string }
	if err := read(&hello); err != nil {
		return err
	}
	if token == "" || len(hello.Nonce) != 32 {
		return errors.New("not the extension")
	}
	nonce := chromeext.Nonce()
	out, _ := json.Marshal(map[string]string{"proof": chromeext.Proof(token, "server", hello.Nonce), "nonce": nonce, "version": chromeext.Version()})
	if err := ws.Write(ctx, websocket.MessageText, out); err != nil {
		return err
	}
	var answer struct{ Proof string }
	if err := read(&answer); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(answer.Proof), []byte(chromeext.Proof(token, "extension", nonce))) != 1 {
		return errors.New("not the extension")
	}
	return nil
}

func (b *Bridge) write(ctx context.Context, m bridgeMessage) error {
	b.mu.Lock()
	ws := b.ws
	b.mu.Unlock()
	if ws == nil {
		return errClosed
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	// Not the caller's context: a write cut short would close the connection for every session.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return ws.Write(ctx, websocket.MessageText, data)
}

// Done tells the extension that owner's answer ended: it closes the tabs that session opened.
func (b *Bridge) Done(owner string) {
	if b.Connected() {
		_ = b.write(context.Background(), bridgeMessage{Done: owner})
	}
}

// open starts a channel for a session of owner.
func (b *Bridge) open(ctx context.Context, id, owner string) (*bridgeChannel, error) {
	c := &bridgeChannel{b: b, id: id, in: make(chan []byte, 64), done: make(chan struct{})}
	b.mu.Lock()
	if b.ws == nil {
		b.mu.Unlock()
		return nil, ErrNoChrome
	}
	b.chans[id] = c
	b.mu.Unlock()
	if err := b.write(ctx, bridgeMessage{Ch: id, Open: true, Owner: owner}); err != nil {
		c.close()
		return nil, ErrNoChrome
	}
	return c, nil
}

// bridgeChannel is the wire (cdp.go) of one session in the person's Chrome.
type bridgeChannel struct {
	b    *Bridge
	id   string
	in   chan []byte
	done chan struct{}
	once sync.Once
}

func (c *bridgeChannel) end() { c.once.Do(func() { close(c.done) }) }

func (c *bridgeChannel) read() ([]byte, error) {
	select {
	case data := <-c.in:
		return data, nil
	case <-c.done:
		return nil, errClosed
	}
}

func (c *bridgeChannel) write(ctx context.Context, data []byte) error {
	select {
	case <-c.done:
		return errClosed
	default:
	}
	return c.b.write(ctx, bridgeMessage{Ch: c.id, Msg: data})
}

func (c *bridgeChannel) close() {
	c.b.mu.Lock()
	mine := c.b.chans[c.id] == c
	if mine {
		delete(c.b.chans, c.id)
	}
	c.b.mu.Unlock()
	if mine {
		_ = c.b.write(context.Background(), bridgeMessage{Ch: c.id, Close: true})
	}
	c.end()
}
