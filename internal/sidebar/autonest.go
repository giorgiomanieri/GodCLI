package sidebar

import (
	"context"
	"time"
)

// AutoNest puts child under parent the first time it is seen, unless it is already under another;
// it reports whether it did.
func (s *Store) AutoNest(ctx context.Context, child, parent Ref) (bool, error) {
	var seen int
	if err := s.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM sidebar_auto_nested WHERE provider = ?1 AND session_id = ?2)
		+ (SELECT COUNT(*) FROM more_nested_sessions WHERE provider = ?1 AND session_id = ?2)`, child.Provider, child.ID).Scan(&seen); err != nil || seen > 0 {
		return false, err
	}
	if err := s.SetParent(ctx, child, parent); err != nil {
		return false, err
	}
	_, err := s.db.ExecContext(ctx, "INSERT OR IGNORE INTO sidebar_auto_nested (provider, session_id, at) VALUES (?, ?, ?)", child.Provider, child.ID, time.Now().UnixMilli())
	return true, err
}
