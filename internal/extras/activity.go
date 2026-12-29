// Package extras holds the services of the extras block: queued, scheduled and
// draft messages, side questions, voice, API keys for agents and webhooks.
package extras

import (
	"encoding/json"
	"sync"
	"time"
)

// Key names a session.
type Key struct{ Provider, Session string }

type sessionState struct {
	state string
	// turns counts the turns that ended (working → idle).
	turns int
	// sentAt is when a message was last sent by this block and no turn started since.
	sentAt time.Time
}

// Activity follows what each session is doing from the chat's events
// ("activity" with state working, waiting or idle).
type Activity struct {
	mu       sync.Mutex
	sessions map[Key]*sessionState
	now      func() time.Time
	// OnIdle is called (outside the lock) when a session's turn ends.
	OnIdle func(Key)
	// OnResumed is called when a turn that waited for the person goes on.
	OnResumed func(Key)
	// OnRenamed is called when a session goes on under a new id (after /clear).
	OnRenamed func(from, to Key)
}

// SendGrace is how long a message just sent counts as a turn about to start.
const SendGrace = 45 * time.Second

// NewActivity returns an empty tracker.
func NewActivity() *Activity {
	return &Activity{sessions: map[Key]*sessionState{}, now: time.Now}
}

func (a *Activity) get(k Key) *sessionState {
	s := a.sessions[k]
	if s == nil {
		s = &sessionState{state: "idle"}
		a.sessions[k] = s
	}
	return s
}

// Run reads encoded events (as the Bus sends them) until ch closes.
func (a *Activity) Run(ch <-chan []byte) {
	for data := range ch {
		a.Handle(data)
	}
}

// Handle reads one encoded event.
func (a *Activity) Handle(data []byte) {
	var e struct {
		Type, Provider, SessionID, State, PreviousSessionID, Reason string
	}
	if json.Unmarshal(data, &e) != nil || e.SessionID == "" {
		return
	}
	switch e.Type {
	case "activity":
		a.set(Key{e.Provider, e.SessionID}, e.State)
	case "session_started":
		if e.PreviousSessionID != "" && e.PreviousSessionID != e.SessionID {
			from, to := Key{e.Provider, e.PreviousSessionID}, Key{e.Provider, e.SessionID}
			a.mu.Lock()
			if s := a.sessions[from]; s != nil {
				delete(a.sessions, from)
				a.sessions[to] = s
			}
			a.mu.Unlock()
			if a.OnRenamed != nil {
				a.OnRenamed(from, to)
			}
		}
	}
}

func (a *Activity) set(k Key, state string) {
	if state != "working" && state != "waiting" && state != "idle" {
		return
	}
	a.mu.Lock()
	s := a.get(k)
	ended := state == "idle" && s.state != "idle"
	resumed := state == "working" && s.state == "waiting"
	if state != "idle" {
		s.sentAt = time.Time{}
	}
	if ended {
		s.turns++
		s.sentAt = time.Time{}
	}
	s.state = state
	a.mu.Unlock()
	if ended && a.OnIdle != nil {
		a.OnIdle(k)
	}
	if resumed && a.OnResumed != nil {
		a.OnResumed(k)
	}
}

// Busy reports whether a session is in a turn, waits on a permission, or was
// just sent a message whose turn has not started yet.
func (a *Activity) Busy(k Key) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[k]
	if s == nil {
		return false
	}
	if s.state != "idle" {
		return true
	}
	return !s.sentAt.IsZero() && a.now().Sub(s.sentAt) < SendGrace
}

// Working reports whether the session is in a turn (or waits on a permission).
func (a *Activity) Working(k Key) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[k]
	return s != nil && s.state != "idle"
}

// InTurn reports whether the session works now, waiting for nobody.
func (a *Activity) InTurn(k Key) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[k]
	return s != nil && s.state == "working"
}

// Sent records that a message was just sent to a session.
func (a *Activity) Sent(k Key) {
	a.mu.Lock()
	a.get(k).sentAt = a.now()
	a.mu.Unlock()
}

// Turns is how many turns of the session have ended since GodCLI started.
func (a *Activity) Turns(k Key) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[k]; s != nil {
		return s.turns
	}
	return 0
}

// Forget marks idle a session whose CLI is gone (its turn count stays).
func (a *Activity) Forget(k Key) {
	a.mu.Lock()
	if s := a.sessions[k]; s != nil {
		s.state, s.sentAt = "idle", time.Time{}
	}
	a.mu.Unlock()
}
