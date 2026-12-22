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

// AutoNested is a session GodCLI nested by itself, and whether it is set aside.
type AutoNested struct {
	Ref
	Archived bool
}

// AutoNested lists the sessions AutoNest put under another.
func (s *Store) AutoNested(ctx context.Context) ([]AutoNested, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT provider, session_id, archived_at IS NOT NULL FROM sidebar_auto_nested")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutoNested
	for rows.Next() {
		var a AutoNested
		if err := rows.Scan(&a.Provider, &a.ID, &a.Archived); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAside takes an auto-nested session out of the lists once its work is done, or brings it back.
func (s *Store) SetAside(ctx context.Context, r Ref, on bool) error {
	var at any
	if on {
		at = time.Now().UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, "UPDATE sidebar_auto_nested SET archived_at = ? WHERE provider = ? AND session_id = ?", at, r.Provider, r.ID)
	return err
}
