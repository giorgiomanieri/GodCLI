package sidebar

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Live follows, from the chat's events, which sessions have a CLI running in GodCLI and what
// it does: "working", "waiting" (on a permission) or "idle". The sidebar reads it when it
// loads, then keeps up from the same events on its socket.
type Live struct {
	mu       sync.Mutex
	sessions map[Ref]liveState
}

// liveState is what a session does; background: its turn ended with work still running.
type liveState struct {
	state      string
	background bool
	// asks: a question it no longer waits on is still open for the person.
	asks bool
}

// NewLive returns an empty tracker.
func NewLive() *Live { return &Live{sessions: map[Ref]liveState{}} }

// Run reads encoded events (as the Bus sends them) until ch closes.
func (l *Live) Run(ch <-chan []byte) {
	for data := range ch {
		l.Handle(data)
	}
}

// Handle reads one encoded event: "activity" sets the state (and "closed" forgets the
// session, its CLI ended), "session_started" counts a new CLI as idle and moves the state
// to the new id after /clear.
func (l *Live) Handle(data []byte) {
	var e struct {
		Type              string `json:"type"`
		Provider          string `json:"provider"`
		SessionID         string `json:"sessionId"`
		State             string `json:"state"`
		Closed            bool   `json:"closed"`
		Background        bool   `json:"background"`
		Asks              bool   `json:"asks"`
		PreviousSessionID string `json:"previousSessionId"`
	}
	if json.Unmarshal(data, &e) != nil {
		return
	}
	r := Ref{Provider: e.Provider, ID: e.SessionID}
	if !r.valid() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch e.Type {
	case "activity":
		switch {
		case e.Closed:
			delete(l.sessions, r)
		case e.State == "working" || e.State == "waiting" || e.State == "idle":
			l.sessions[r] = liveState{e.State, e.Background, e.Asks}
		}
	case "session_started":
		state := liveState{state: "idle"}
		if e.PreviousSessionID != "" && e.PreviousSessionID != e.SessionID {
			prev := Ref{Provider: e.Provider, ID: e.PreviousSessionID}
			if s, ok := l.sessions[prev]; ok {
				state = s
				delete(l.sessions, prev)
			}
		}
		if _, ok := l.sessions[r]; !ok || state.state != "idle" {
			l.sessions[r] = state
		}
	}
}

// LiveSession is one session with a CLI running in GodCLI.
type LiveSession struct {
	Ref
	State string `json:"state"`
	// Background: idle, with work it started still running.
	Background bool `json:"background,omitempty"`
	// Asks: a question it no longer waits on is still open for the person.
	Asks bool `json:"asks,omitempty"`
	// Cwd is the session's folder, from the catalog ("" while not indexed yet).
	Cwd string `json:"cwd"`
}

// Snapshot lists the running sessions, with their folder read from db (nil: no folders).
func (l *Live) Snapshot(ctx context.Context, db *sql.DB) []LiveSession {
	l.mu.Lock()
	out := make([]LiveSession, 0, len(l.sessions))
	for r, s := range l.sessions {
		out = append(out, LiveSession{Ref: r, State: s.state, Background: s.background, Asks: s.asks})
	}
	l.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].ID < out[j].ID
	})
	if db == nil {
		return out
	}
	for i := range out {
		err := db.QueryRowContext(ctx, "SELECT cwd FROM transcripts WHERE provider = ? AND session_id = ? AND subagent = 0 LIMIT 1",
			out[i].Provider, out[i].ID).Scan(&out[i].Cwd)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			break
		}
	}
	return out
}

// Favourite is a session marked as favourite, with its folder.
type Favourite struct {
	Ref
	Cwd string `json:"cwd"`
}

// Favourites lists the favourite (pinned, not archived) sessions the catalog knows, so the
// sidebar's Favourites tab can show their projects before their sessions are loaded.
func (s *Store) Favourites(ctx context.Context) ([]Favourite, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.provider, p.session_id, MIN(t.cwd)
		FROM session_prefs p JOIN transcripts t ON t.provider = p.provider AND t.session_id = p.session_id AND t.subagent = 0
		WHERE p.pinned_at IS NOT NULL AND p.archived_at IS NULL
		GROUP BY p.provider, p.session_id ORDER BY p.pinned_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Favourite{}
	for rows.Next() {
		var f Favourite
		if err := rows.Scan(&f.Provider, &f.ID, &f.Cwd); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
