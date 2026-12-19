package chat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTurns struct {
	mu    sync.Mutex
	turns []Turn
	run   func(ctx context.Context, t Turn, ev TurnEvents) error
}

func (f *fakeTurns) RunTurn(ctx context.Context, t Turn, ev TurnEvents) error {
	f.mu.Lock()
	f.turns = append(f.turns, t)
	f.mu.Unlock()
	return f.run(ctx, t, ev)
}

func (f *fakeTurns) seen() []Turn {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Turn(nil), f.turns...)
}

func listen(t *testing.T, s *Service) (func(typ string) Event, func()) {
	c, stop := s.Bus.Connect()
	return func(typ string) Event {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case data := <-c.Out:
				var e Event
				json.Unmarshal(data, &e)
				if e["type"] == typ {
					return e
				}
			case <-deadline:
				t.Fatalf("no %s event", typ)
			}
		}
	}, stop
}

func waitState(t *testing.T, s *Service, id, want string) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if s.State("cursor", id) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("state %q, want %q", s.State("cursor", id), want)
}

func TestTurnProviderNewSessionAndQueue(t *testing.T) {
	s := New(Config{})
	release := make(chan struct{})
	f := &fakeTurns{run: func(ctx context.Context, tr Turn, ev TurnEvents) error {
		id := tr.SessionID
		if id == "" {
			id = "chat-1"
		}
		ev.Started(id)
		ev.Activity("shell")
		ev.Text("answer to " + tr.Text)
		if tr.Text == "first" {
			<-release
		}
		return nil
	}}
	s.RegisterProvider("cursor", f)
	next, stop := listen(t, s)
	defer stop()
	id, term, err := s.Send(context.Background(), SendRequest{Provider: "cursor", Cwd: t.TempDir(), Text: "first", Model: "auto"})
	if err != nil || id != "chat-1" || term != "" {
		t.Fatalf("send %q %q %v", id, term, err)
	}
	if e := next("session_started"); e["sessionId"] != "chat-1" {
		t.Fatalf("event %v", e)
	}
	waitState(t, s, "chat-1", "working")
	// A message sent during the turn waits for it.
	done, cancel := s.waitTurn(key{"cursor", "chat-1"})
	defer cancel()
	if id2, _, err := s.Send(context.Background(), SendRequest{Provider: "cursor", SessionID: "chat-1", Cwd: t.TempDir(), Text: "second"}); err != nil || id2 != "chat-1" {
		t.Fatalf("queued send %q %v", id2, err)
	}
	close(release)
	if msg := <-done; msg != "answer to first" {
		t.Fatalf("turn end message %q", msg)
	}
	waitState(t, s, "chat-1", "")
	turns := f.seen()
	if len(turns) != 2 || turns[1].SessionID != "chat-1" || turns[1].Text != "second" || turns[0].Model != "auto" {
		t.Fatalf("turns %+v", turns)
	}
}

func TestTurnProviderInterruptAndErrors(t *testing.T) {
	s := New(Config{})
	f := &fakeTurns{run: func(ctx context.Context, tr Turn, ev TurnEvents) error {
		if tr.Text == "fail" {
			return errors.New("not logged in")
		}
		ev.Started("chat-2")
		<-ctx.Done()
		return nil
	}}
	s.RegisterProvider("cursor", f)
	if _, _, err := s.Send(context.Background(), SendRequest{Provider: "cursor", Cwd: ".", Text: "fail"}); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("an error before the session started reaches the send: %v", err)
	}
	if _, _, err := s.Send(context.Background(), SendRequest{Provider: "cursor", SessionID: "../x", Cwd: ".", Text: "x"}); err == nil {
		t.Fatal("invalid id accepted")
	}
	next, stop := listen(t, s)
	defer stop()
	if _, _, err := s.Send(context.Background(), SendRequest{Provider: "cursor", Cwd: ".", Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, "chat-2", "working")
	if !s.busy(key{"cursor", "chat-2"}) {
		t.Fatal("a running turn is busy")
	}
	if err := s.Interrupt("cursor", "chat-2"); err != nil {
		t.Fatal(err)
	}
	for {
		e := next("activity")
		if e["state"] == "idle" {
			if _, has := e["error"]; has {
				t.Fatalf("a stop is not an error: %v", e)
			}
			break
		}
	}
	waitState(t, s, "chat-2", "")
}

func TestTurnProviderPermission(t *testing.T) {
	s := New(Config{})
	got := make(chan *Decision, 1)
	f := &fakeTurns{run: func(ctx context.Context, tr Turn, ev TurnEvents) error {
		ev.Started("ses_3")
		got <- ev.Permission(ctx, PermissionRequest{ToolName: "bash", Input: json.RawMessage(`{"patterns":["ls"]}`)})
		return errors.New("boom")
	}}
	s.RegisterProvider("opencode", f)
	next, stop := listen(t, s)
	defer stop()
	if _, _, err := s.Send(context.Background(), SendRequest{Provider: "opencode", Cwd: ".", Text: "go"}); err != nil {
		t.Fatal(err)
	}
	e := next("permission")
	req := e["request"].(map[string]any)
	if req["sessionId"] != "ses_3" || req["provider"] != "opencode" || req["toolName"] != "bash" {
		t.Fatalf("request %v", req)
	}
	if open := s.Permissions.ForSession("opencode", "ses_3"); len(open) != 1 {
		t.Fatalf("open %v", open)
	}
	s.Permissions.Answer(req["id"].(string), &Decision{Behavior: "allow"})
	if d := <-got; d == nil || d.Behavior != "allow" {
		t.Fatalf("decision %+v", d)
	}
	for {
		e := next("activity")
		if e["state"] == "idle" {
			if e["error"] != "boom" {
				t.Fatalf("the turn's error is shown: %v", e)
			}
			break
		}
	}
}

func TestSendUnknownProvider(t *testing.T) {
	s := New(Config{})
	if _, _, err := s.Send(context.Background(), SendRequest{Provider: "gemini", Cwd: ".", Text: "x"}); err == nil {
		t.Fatal("unknown provider accepted")
	}
}
