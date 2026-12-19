package pty

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

// recv reads chunks from c until want has been seen in the concatenation.
func recv(t *testing.T, c <-chan []byte, want string) string {
	t.Helper()
	var got bytes.Buffer
	deadline := time.After(5 * time.Second)
	for !strings.Contains(got.String(), want) {
		select {
		case b, ok := <-c:
			if !ok {
				t.Fatalf("channel closed; got %q, want %q", got.String(), want)
			}
			got.Write(b)
		case <-deadline:
			t.Fatalf("timeout; got %q, want %q", got.String(), want)
		}
	}
	return got.String()
}

func TestHubFanOutAndReplay(t *testing.T) {
	r, w := io.Pipe()
	h := NewHub(r, HubOptions{})
	a, unsubA := h.Subscribe()
	defer unsubA()
	b, unsubB := h.Subscribe()
	defer unsubB()

	w.Write([]byte("hello "))
	w.Write([]byte("world\n"))
	recv(t, a.C, "hello world")
	recv(t, b.C, "hello world")

	late, unsubLate := h.Subscribe()
	if got := recv(t, late.C, "hello world"); got != "hello world\n" {
		t.Fatalf("replay = %q", got)
	}
	w.Write([]byte("more"))
	recv(t, late.C, "more")
	unsubLate()
	unsubLate() // idempotent
	if _, ok := <-late.C; ok {
		t.Fatal("channel open after unsubscribe")
	}
	if n := h.Subscribers(); n != 2 {
		t.Fatalf("Subscribers = %d, want 2", n)
	}

	w.Close()
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("hub did not end")
	}
	if err := h.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	for _, s := range []*Subscriber{a, b} {
		for range s.C { // drain until closed
		}
	}
	after, _ := h.Subscribe()
	recv(t, after.C, "more")
	if _, ok := <-after.C; ok {
		t.Fatal("subscriber after end: channel not closed")
	}
}

func TestHubSlowSubscriberIsDropped(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	h := NewHub(r, HubOptions{SubscriberBuffer: 2})
	slow, _ := h.Subscribe()
	fast, unsub := h.Subscribe()
	defer unsub()
	// publish is what the reading goroutine calls; it must never block.
	for i := range 10 {
		h.publish([]byte{'a' + byte(i)})
		if got := string(<-fast.C); got != string(rune('a'+i)) {
			t.Fatalf("fast got %q", got)
		}
	}
	if !slow.Lagged() {
		t.Fatal("slow subscriber not marked lagged")
	}
	if fast.Lagged() {
		t.Fatal("fast subscriber marked lagged")
	}
	n := 0
	for range slow.C {
		n++
	}
	if n != 3 { // SubscriberBuffer plus the slot kept for the replay
		t.Fatalf("slow got %d chunks before being dropped, want 3", n)
	}
	if got := h.Subscribers(); got != 1 {
		t.Fatalf("Subscribers = %d, want 1", got)
	}
}

func TestRingIsBounded(t *testing.T) {
	tests := []struct {
		name   string
		size   int
		writes []string
		want   string
	}{
		{"fits", 8, []string{"abc", "de"}, "abcde"},
		{"exact", 5, []string{"abc", "de"}, "abcde"},
		{"wraps", 5, []string{"abc", "def"}, "bcdef"},
		{"wraps twice", 4, []string{"ab", "cd", "ef", "g"}, "defg"},
		{"chunk larger than ring", 4, []string{"x", "0123456789"}, "6789"},
		{"aligns to a line after wrap", 6, []string{"ab\ncdefg"}, "cdefg"},
		{"no newline keeps all", 4, []string{"abcdef"}, "cdef"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Hub{ring: make([]byte, tt.size)}
			for _, w := range tt.writes {
				h.appendRing([]byte(w))
			}
			if h.n > tt.size {
				t.Fatalf("ring holds %d bytes, cap %d", h.n, tt.size)
			}
			if got := string(h.snapshot()); got != tt.want {
				t.Fatalf("snapshot = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHubScrollbackBoundedEndToEnd(t *testing.T) {
	r, w := io.Pipe()
	h := NewHub(r, HubOptions{Scrollback: 1024})
	payload := bytes.Repeat([]byte("0123456789abcdef"), 1<<12) // 64 KiB, no newlines
	w.Write(payload)
	w.Close()
	<-h.Done()
	sb := h.Scrollback()
	if len(sb) != 1024 || !bytes.Equal(sb, payload[len(payload)-1024:]) {
		t.Fatalf("scrollback len %d, want last 1024 bytes", len(sb))
	}
}

func TestTerminalEnv(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want map[string]string
	}{
		{"adds defaults", []string{"A=1"}, map[string]string{"A": "1", "TERM": "xterm-256color", "COLORTERM": "truecolor", "FORCE_COLOR": "3"}},
		{"caller wins", []string{"TERM=dumb"}, map[string]string{"TERM": "dumb", "COLORTERM": "truecolor"}},
		{"drive variable kept", []string{"=C:=C:\\x"}, map[string]string{"=C:": "C:\\x", "TERM": "xterm-256color"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]string{}
			for _, kv := range TerminalEnv(tt.env) {
				k := envKey(kv)
				if _, dup := got[k]; dup {
					t.Fatalf("duplicate key %q", k)
				}
				got[k] = kv[len(k)+1:]
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
	t.Run("nil inherits and overrides", func(t *testing.T) {
		t.Setenv("TERM", "dumb")
		n := 0
		for _, kv := range TerminalEnv(nil) {
			if keyEqual(envKey(kv), "TERM") {
				n++
				if kv != "TERM=xterm-256color" {
					t.Errorf("got %q", kv)
				}
			}
		}
		if n != 1 {
			t.Errorf("TERM appears %d times", n)
		}
	})
}
