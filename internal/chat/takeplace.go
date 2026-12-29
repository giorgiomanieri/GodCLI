package chat

import (
	"context"
	"log"
	"time"
)

// takePlaceEvery and takePlaceFor: how often and how long the old session waits for the new
// one's transcript. Claude with many MCP servers takes a minute or more to write it.
var (
	takePlaceEvery = time.Second
	takePlaceFor   = 30 * time.Minute
)

// takePlace puts the session a handoff started where the old one was: name, icon and pin, the
// parent it was nested under and the sessions nested under it. The old one goes to the trash once
// the new one has a transcript: if its CLI never starts, the old one stays in the list.
func (s *Service) takePlace(old, now key) {
	if s.db == nil || old == now {
		return
	}
	ctx := context.Background()
	s.keepTitle(ctx, old, now)
	exec := func(q string, args ...any) {
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			log.Printf("chat: session %s in place of %s: %v", now.session, old.session, err)
		}
	}
	exec(`INSERT INTO session_prefs (provider, session_id, pinned_at)
		SELECT ?, ?, pinned_at FROM session_prefs WHERE provider = ? AND session_id = ? AND pinned_at IS NOT NULL
		ON CONFLICT (provider, session_id) DO UPDATE SET pinned_at = COALESCE(session_prefs.pinned_at, excluded.pinned_at)`,
		now.provider, now.session, old.provider, old.session)
	exec(`INSERT OR IGNORE INTO more_nested_sessions (provider, session_id, parent_provider, parent_session_id, depth, created_at)
		SELECT ?, ?, parent_provider, parent_session_id, depth, created_at FROM more_nested_sessions WHERE provider = ? AND session_id = ?`,
		now.provider, now.session, old.provider, old.session)
	exec(`UPDATE more_nested_sessions SET parent_provider = ?, parent_session_id = ? WHERE parent_provider = ? AND parent_session_id = ?`,
		now.provider, now.session, old.provider, old.session)
	changed := func() {
		s.Bus.Broadcast(Event{"type": "session_replaced", "provider": now.provider, "sessionId": now.session,
			"previousProvider": old.provider, "previousSessionId": old.session})
	}
	changed()
	go func() {
		for end := time.Now().Add(takePlaceFor); time.Now().Before(end); time.Sleep(takePlaceEvery) {
			var seen int
			if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM transcripts WHERE provider = ? AND session_id = ?",
				now.provider, now.session).Scan(&seen); err != nil || seen == 0 {
				continue
			}
			exec(`INSERT INTO session_prefs (provider, session_id, archived_at) VALUES (?, ?, ?)
				ON CONFLICT (provider, session_id) DO UPDATE SET archived_at = COALESCE(session_prefs.archived_at, excluded.archived_at)`,
				old.provider, old.session, time.Now().UnixMilli())
			changed()
			return
		}
	}()
}
