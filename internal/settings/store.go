package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// ErrNoUser is returned while the single GodCLI user does not exist yet.
var ErrNoUser = errors.New("no user yet")

// Store keeps the settings in the database (table user_settings).
type Store struct {
	db *sql.DB
	mu sync.Mutex
	// OnChange, when set, is called after every change with the old and new settings.
	OnChange func(old, new Settings)
}

// NewStore returns the settings kept in db (opened by store.Open).
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// Get returns a user's settings, the default when they never changed any.
func (s *Store) Get(ctx context.Context, userID int64) (Settings, error) {
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT data FROM user_settings WHERE user_id = ?", userID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Default(), nil
	}
	if err != nil {
		return Default(), err
	}
	return Parse([]byte(data)), nil
}

// Update merges patch into a user's settings, saves them and returns the result.
func (s *Store) Update(ctx context.Context, userID int64, patch map[string]any) (Settings, error) {
	s.mu.Lock()
	old, err := s.Get(ctx, userID)
	if err != nil {
		s.mu.Unlock()
		return old, err
	}
	next := Merge(old, patch)
	data, _ := json.Marshal(next)
	_, err = s.db.ExecContext(ctx, `INSERT INTO user_settings (user_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`,
		userID, string(data), time.Now().Unix())
	s.mu.Unlock()
	if err != nil {
		return old, err
	}
	if s.OnChange != nil && old != next {
		s.OnChange(old, next)
	}
	return next, nil
}

func (s *Store) owner(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, "SELECT id FROM users ORDER BY id LIMIT 1").Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoUser
	}
	return id, err
}

// Owner returns the settings of GodCLI's single user, for what runs without a
// request (the notifiers, the window); the default when there is none yet.
func (s *Store) Owner(ctx context.Context) Settings {
	id, err := s.owner(ctx)
	if err != nil {
		return Default()
	}
	st, _ := s.Get(ctx, id)
	return st
}

// UpdateOwner changes the settings of GodCLI's single user.
func (s *Store) UpdateOwner(ctx context.Context, patch map[string]any) (Settings, error) {
	id, err := s.owner(ctx)
	if err != nil {
		return Default(), err
	}
	return s.Update(ctx, id, patch)
}
