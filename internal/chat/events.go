package chat

import (
	"encoding/json"
	"sync"
)

// Event is one message to the interface over /api/events.
type Event map[string]any

// Client is one connected interface: its outgoing queue and the session it shows.
type Client struct {
	// Out carries encoded events; when it is full the client is too slow and is dropped.
	Out chan []byte

	mu                sync.Mutex
	provider, session string
	// side is the session of a second chat beside the first (the skill creator's).
	sideProvider, side string
	closed             bool
	local              bool
}

// SetLocal marks the client as an interface on this computer (the window, a browser here).
func (c *Client) SetLocal() {
	c.mu.Lock()
	c.local = true
	c.mu.Unlock()
}

func (c *Client) isLocal() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.local
}

// Watch sets the session this client shows ("" for none).
func (c *Client) Watch(provider, session string) {
	c.mu.Lock()
	c.provider, c.session = provider, session
	c.mu.Unlock()
}

// WatchSide records the session of the chat beside the first one ("" when none).
func (c *Client) WatchSide(provider, session string) {
	c.mu.Lock()
	c.sideProvider, c.side = provider, session
	c.mu.Unlock()
}

func (c *Client) watching() [2][2]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return [2][2]string{{c.provider, c.session}, {c.sideProvider, c.side}}
}

// Bus fans events out to the connected clients.
type Bus struct {
	mu      sync.Mutex
	clients map[*Client]struct{}
}

// NewBus returns an empty Bus.
func NewBus() *Bus { return &Bus{clients: map[*Client]struct{}{}} }

// Connect registers a client; call the returned function when it disconnects.
func (b *Bus) Connect() (*Client, func()) {
	c := &Client{Out: make(chan []byte, 256)}
	b.mu.Lock()
	b.clients[c] = struct{}{}
	b.mu.Unlock()
	return c, func() { b.drop(c) }
}

func (b *Bus) drop(c *Client) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.clients[c]; ok {
		delete(b.clients, c)
		c.mu.Lock()
		if !c.closed {
			c.closed = true
			close(c.Out)
		}
		c.mu.Unlock()
	}
}

// Broadcast sends an event to every client.
func (b *Bus) Broadcast(e Event) { b.send(e, func(*Client) bool { return true }) }

// ToClient sends an event to one client.
func (b *Bus) ToClient(c *Client, e Event) {
	b.send(e, func(x *Client) bool { return x == c })
}

// ToWatchers sends an event to the clients showing a session.
func (b *Bus) ToWatchers(provider, session string, e Event) {
	b.send(e, func(c *Client) bool {
		w, k := c.watching(), [2]string{provider, session}
		return w[0] == k || w[1] == k
	})
}

// ToLocal sends an event to the interfaces on this computer.
func (b *Bus) ToLocal(e Event) { b.send(e, (*Client).isLocal) }

// Watched returns the sessions some client shows, as provider/session pairs.
func (b *Bus) Watched() map[[2]string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[[2]string]bool{}
	for c := range b.clients {
		for _, w := range c.watching() {
			if w[1] != "" {
				out[w] = true
			}
		}
	}
	return out
}

func (b *Bus) send(e Event, to func(*Client) bool) {
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	b.mu.Lock()
	var slow []*Client
	for c := range b.clients {
		if !to(c) {
			continue
		}
		select {
		case c.Out <- data:
		default:
			slow = append(slow, c)
		}
	}
	b.mu.Unlock()
	for _, c := range slow {
		b.drop(c)
	}
}
