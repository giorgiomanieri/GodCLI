package pty

import (
	"bytes"
	"io"
	"sync"
)

// Hub defaults.
const (
	// DefaultScrollback is the size of the scrollback ring in bytes.
	DefaultScrollback = 256 << 10
	// DefaultSubscriberBuffer is how many chunks a subscriber may fall behind
	// before it is dropped.
	DefaultSubscriberBuffer = 256
	// readChunk is the size of one read from the source.
	readChunk = 32 << 10
	// replayAlignWindow is how far into a wrapped ring the replay looks for a
	// line start, so it does not begin in the middle of an escape sequence.
	replayAlignWindow = 4 << 10
)

// HubOptions configures a Hub. Zero values select the defaults.
type HubOptions struct {
	// Scrollback is the size in bytes of the ring replayed to new subscribers.
	Scrollback int
	// SubscriberBuffer is how many chunks a subscriber may hold unread before
	// it is dropped; its channel has one more slot, for the replay.
	SubscriberBuffer int
}

// Hub reads a terminal's output and delivers it to any number of subscribers,
// keeping the most recent bytes in a bounded ring for subscribers that join
// late.
//
// The reading goroutine never blocks on a subscriber: one whose channel is
// full is dropped, marked lagged and has its channel closed; it can subscribe
// again to get the scrollback and continue.
type Hub struct {
	src     io.Reader
	bufSize int

	mu      sync.Mutex
	ring    []byte
	start   int // index of the oldest byte in ring
	n       int // bytes held in ring
	wrapped bool
	subs    map[*Subscriber]struct{}
	ended   bool
	err     error

	done chan struct{}
}

// Subscriber receives a Hub's output on C.
//
// Chunks sent on C are shared with the other subscribers and must not be
// modified. C is closed when the subscriber unsubscribes, lags or the source
// ends.
type Subscriber struct {
	// C delivers output: first the scrollback, if any, then each new chunk.
	C <-chan []byte

	c      chan []byte
	lagged bool // guarded by the hub's mu
	hub    *Hub
}

// NewHub starts reading src (usually a *Terminal) in a new goroutine and
// returns the Hub that fans its output out. The goroutine ends when src
// returns an error, io.EOF included.
func NewHub(src io.Reader, opts HubOptions) *Hub {
	if opts.Scrollback <= 0 {
		opts.Scrollback = DefaultScrollback
	}
	if opts.SubscriberBuffer <= 0 {
		opts.SubscriberBuffer = DefaultSubscriberBuffer
	}
	h := &Hub{
		src:     src,
		bufSize: opts.SubscriberBuffer,
		ring:    make([]byte, opts.Scrollback),
		subs:    make(map[*Subscriber]struct{}),
		done:    make(chan struct{}),
	}
	go h.run()
	return h
}

func (h *Hub) run() {
	buf := make([]byte, readChunk)
	for {
		n, err := h.src.Read(buf)
		if n > 0 {
			h.publish(buf[:n])
		}
		if err != nil {
			h.mu.Lock()
			h.ended = true
			if err != io.EOF {
				h.err = err
			}
			for s := range h.subs {
				close(s.c)
			}
			clear(h.subs)
			h.mu.Unlock()
			close(h.done)
			return
		}
	}
}

// publish appends p to the ring and hands one shared copy to each subscriber.
func (h *Hub) publish(p []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.appendRing(p)
	if len(h.subs) == 0 {
		return
	}
	chunk := bytes.Clone(p)
	for s := range h.subs {
		select {
		case s.c <- chunk:
		default:
			s.lagged = true
			close(s.c)
			delete(h.subs, s)
		}
	}
}

func (h *Hub) appendRing(p []byte) {
	size := len(h.ring)
	if len(p) >= size {
		copy(h.ring, p[len(p)-size:])
		h.start, h.n = 0, size
		h.wrapped = true
		return
	}
	end := (h.start + h.n) % size
	c := copy(h.ring[end:], p)
	copy(h.ring, p[c:])
	if over := h.n + len(p) - size; over > 0 {
		h.start = (h.start + over) % size
		h.n = size
		h.wrapped = true
	} else {
		h.n += len(p)
	}
}

// snapshot returns a copy of the ring, oldest byte first. Once the ring has
// wrapped it starts after the first newline in its first few KiB, so a replay
// does not open inside a cut escape sequence or character. Callers hold mu.
func (h *Hub) snapshot() []byte {
	out := make([]byte, h.n)
	c := copy(out, h.ring[h.start:min(h.start+h.n, len(h.ring))])
	copy(out[c:], h.ring[:h.n-c])
	if h.wrapped {
		if i := bytes.IndexByte(out[:min(len(out), replayAlignWindow)], '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return out
}

// Scrollback returns a copy of the bytes currently held in the ring.
func (h *Hub) Scrollback() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshot()
}

// Subscribe registers a subscriber. Its channel first receives the scrollback,
// if any, then every later chunk. The returned function unsubscribes and
// closes the channel; it is safe to call more than once. Subscribing after the
// source ended yields the scrollback followed by a closed channel.
func (h *Hub) Subscribe() (*Subscriber, func()) {
	c := make(chan []byte, h.bufSize+1) // +1 for the replay
	s := &Subscriber{C: c, c: c, hub: h}
	h.mu.Lock()
	if h.n > 0 {
		c <- h.snapshot()
	}
	if h.ended {
		close(c)
	} else {
		h.subs[s] = struct{}{}
	}
	h.mu.Unlock()
	return s, s.unsubscribe
}

func (s *Subscriber) unsubscribe() {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		close(s.c)
	}
}

// Lagged reports whether the subscriber was dropped for falling behind.
func (s *Subscriber) Lagged() bool {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.lagged
}

// Subscribers returns the number of active subscribers.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Done is closed when the source has ended and every subscriber's channel has
// been closed.
func (h *Hub) Done() <-chan struct{} { return h.done }

// Err returns the source's error once Done is closed; io.EOF reads as nil.
func (h *Hub) Err() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.err
}
