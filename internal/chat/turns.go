package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// TurnProvider runs an agent CLI that takes one process per turn (Cursor, OpenCode)
// instead of an interactive terminal. Its history is a mirror the catalog reads, so
// the chat shows its messages like Claude's and Codex's.
type TurnProvider interface {
	// RunTurn runs one turn and reports what happens on events; it returns when the
	// turn ends, or soon after ctx is cancelled (the user stopped it).
	RunTurn(ctx context.Context, t Turn, events TurnEvents) error
}

// Turn is one message for a per-turn CLI.
type Turn struct {
	// SessionID is the CLI's own id; empty for a new session.
	SessionID, Cwd, Text, Model, Effort string
	// System gives what GodCLI adds to the agent's instructions for a session id (the
	// work-queue rules); nil or "" for none.
	System func(sessionID string) string
}

// TurnEvents is how a TurnProvider tells the chat what happens during a turn.
// Every function may be called from any goroutine.
type TurnEvents struct {
	// Started is called once, with the session id, as soon as the CLI tells it.
	Started func(sessionID string)
	// Activity reports work, with the tool in use ("" for none).
	Activity func(tool string)
	// Permission asks the user and blocks until the answer (nil: no answer).
	Permission func(ctx context.Context, req PermissionRequest) *Decision
	// Text is the agent's latest text: the one left at the end is the turn's last message.
	Text func(text string)
}

// turnProc is the turn running for a Cursor or OpenCode session, and what waits after it.
type turnProc struct {
	state  string
	cancel context.CancelFunc
	queue  []SendRequest
	last   string
}

// startTimeout is how long a send waits for the CLI to say its session id.
var startTimeout = 90 * time.Second

// RegisterProvider makes a per-turn CLI available under a provider name.
func (s *Service) RegisterProvider(name string, p TurnProvider) {
	s.mu.Lock()
	s.providers[name] = p
	s.mu.Unlock()
}

func (s *Service) turnProvider(name string) TurnProvider {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.providers[name]
}

// sendTurn runs a turn of a per-turn CLI; a message sent while a turn runs waits
// for its end. It returns the session id once the CLI has told it.
func (s *Service) sendTurn(ctx context.Context, p TurnProvider, r SendRequest, text string) (string, error) {
	r.Text = text
	if r.SessionID != "" {
		if !validID(r.SessionID) {
			return "", errors.New("invalid session id")
		}
		k := key{r.Provider, r.SessionID}
		s.mu.Lock()
		if tp := s.turns[k]; tp != nil {
			tp.queue = append(tp.queue, r)
			s.mu.Unlock()
			return r.SessionID, nil
		}
		s.mu.Unlock()
	}
	started := make(chan string, 1)
	failed := make(chan error, 1)
	go s.runTurns(p, r, started, failed)
	timer := time.NewTimer(startTimeout)
	defer timer.Stop()
	select {
	case id := <-started:
		return id, nil
	case err := <-failed:
		return "", err
	case <-timer.C:
		return "", fmt.Errorf("%s did not start in time", agentName[r.Provider])
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// runTurns runs a turn, then the messages queued during it, one turn each.
func (s *Service) runTurns(p TurnProvider, r SendRequest, started chan<- string, failed chan<- error) {
	k := key{r.Provider, r.SessionID}
	if k.session == "" {
		k.session = pendingPrefix + newUUID()
	}
	ctx, cancel := context.WithCancel(context.Background())
	tp := &turnProc{state: "working", cancel: cancel}
	s.mu.Lock()
	s.turns[k] = tp
	s.mu.Unlock()

	var once sync.Once
	announce := func(id string) {
		once.Do(func() {
			if !validID(id) {
				return
			}
			s.mu.Lock()
			if k.session != id {
				delete(s.turns, k)
				k = key{k.provider, id}
				s.turns[k] = tp
			}
			s.mu.Unlock()
			if r.SessionID == "" {
				s.Bus.Broadcast(Event{"type": "session_started", "provider": k.provider, "sessionId": id})
			}
			s.Bus.Broadcast(Event{"type": "activity", "provider": k.provider, "sessionId": id, "state": "working"})
			started <- id
		})
	}
	current := func() key {
		s.mu.Lock()
		defer s.mu.Unlock()
		return k
	}
	events := TurnEvents{
		Started: announce,
		Activity: func(tool string) {
			kk := current()
			if publicID(kk.session) == "" {
				return
			}
			e := Event{"type": "activity", "provider": kk.provider, "sessionId": kk.session, "state": "working"}
			if tool != "" {
				e["tool"] = tool
			}
			s.setTurnState(kk, "working")
			s.Bus.Broadcast(e)
		},
		Permission: func(pctx context.Context, req PermissionRequest) *Decision {
			return s.askTurnPermission(pctx, current(), req)
		},
		Text: func(text string) {
			s.mu.Lock()
			tp.last = text
			s.mu.Unlock()
		},
	}
	for {
		cwd := r.Cwd
		err := p.RunTurn(ctx, Turn{SessionID: publicID(current().session), Cwd: r.Cwd, Text: r.Text, Model: r.Model, Effort: r.Effort,
			System: func(id string) string { return s.turnSystem(cwd, id) }}, events)
		kk := current()
		if publicID(kk.session) == "" {
			// It ended before telling its id: the send gets the error.
			s.mu.Lock()
			delete(s.turns, kk)
			s.mu.Unlock()
			cancel()
			if err == nil {
				err = fmt.Errorf("%s ended without starting a session", agentName[r.Provider])
			}
			failed <- err
			return
		}
		stopped := ctx.Err() != nil
		e := Event{"type": "activity", "provider": kk.provider, "sessionId": kk.session, "state": "idle"}
		if err != nil && !stopped {
			e["error"] = cleanError(err)
		}
		s.mu.Lock()
		last := tp.last
		tp.last = ""
		var next *SendRequest
		if len(tp.queue) > 0 && !stopped {
			n := tp.queue[0]
			tp.queue = tp.queue[1:]
			next = &n
		} else {
			delete(s.turns, kk)
		}
		s.mu.Unlock()
		s.Bus.Broadcast(e)
		s.endTurn(kk, last)
		if next == nil {
			cancel()
			return
		}
		r = *next
		s.setTurnState(kk, "working")
		s.Bus.Broadcast(Event{"type": "activity", "provider": kk.provider, "sessionId": kk.session, "state": "working"})
	}
}

func (s *Service) setTurnState(k key, state string) {
	s.mu.Lock()
	if tp := s.turns[k]; tp != nil {
		tp.state = state
	}
	s.mu.Unlock()
}

// askTurnPermission shows a permission card for a per-turn CLI and waits for the answer.
func (s *Service) askTurnPermission(ctx context.Context, k key, req PermissionRequest) *Decision {
	req.Provider, req.SessionID = k.provider, k.session
	if len(req.Input) == 0 {
		req.Input = json.RawMessage("{}")
	}
	open, answer := s.Permissions.Open(req)
	defer s.Permissions.Close(open.ID)
	s.Bus.Broadcast(Event{"type": "permission", "request": open})
	s.setTurnState(k, "waiting")
	s.Bus.Broadcast(Event{"type": "activity", "provider": k.provider, "sessionId": k.session, "state": "waiting", "tool": req.ToolName})
	defer func() {
		s.Bus.Broadcast(Event{"type": "permission_resolved", "id": open.ID, "provider": k.provider, "sessionId": k.session})
		s.setTurnState(k, "working")
		s.Bus.Broadcast(Event{"type": "activity", "provider": k.provider, "sessionId": k.session, "state": "working"})
	}()
	select {
	case d := <-answer:
		return d
	case <-ctx.Done():
		return nil
	}
}

// interruptTurn stops the running turn of a per-turn CLI; the queued messages are dropped.
func (s *Service) interruptTurn(k key) bool {
	s.mu.Lock()
	tp := s.turns[k]
	if tp != nil {
		tp.queue = nil
	}
	s.mu.Unlock()
	if tp == nil {
		return false
	}
	tp.cancel()
	return true
}

// cleanError keeps an error short and on one line for the interface.
func cleanError(err error) string {
	msg := strings.Join(strings.Fields(err.Error()), " ")
	if r := []rune(msg); len(r) > 500 {
		msg = string(r[:500]) + "…"
	}
	return msg
}
