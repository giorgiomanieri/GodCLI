package composer

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The permission modes, named as Claude names them. Codex takes three of
// them, mapped to its sandbox and approval policy when it starts (see
// terminals.Request.PermissionMode).
const (
	ModeDefault     = "default"
	ModeAuto        = "auto"
	ModeAcceptEdits = "acceptEdits"
	ModePlan        = "plan"
	ModeBypass      = "bypassPermissions"
)

// Modes are the permission modes an agent can start with, in menu order.
func Modes(provider string) []string {
	switch provider {
	case "claude":
		return []string{ModeDefault, ModeAuto, ModeAcceptEdits, ModePlan, ModeBypass}
	case "codex":
		return []string{ModeDefault, ModeAcceptEdits, ModeBypass}
	}
	return nil
}

// ValidMode says an agent can start with a mode.
func ValidMode(provider, mode string) bool {
	for _, m := range Modes(provider) {
		if m == mode {
			return true
		}
	}
	return false
}

// newSession is the session id under which the choice for new sessions is kept.
const newSession = ""

// Store keeps the permission mode of each session, and the one new sessions
// of an agent start with (table composer_permission_modes).
type Store struct {
	DB *sql.DB
}

// Mode is the mode chosen for a session ("" for the choice of new sessions);
// ModeDefault when nothing was chosen.
func (s *Store) Mode(ctx context.Context, provider, sessionID string) string {
	if s == nil || s.DB == nil {
		return ModeDefault
	}
	var m string
	err := s.DB.QueryRowContext(ctx, "SELECT mode FROM composer_permission_modes WHERE provider = ? AND session_id = ?", provider, sessionID).Scan(&m)
	if err != nil || !ValidMode(provider, m) {
		return ModeDefault
	}
	return m
}

// SetMode records the mode of a session ("" sets the choice of new sessions).
func (s *Store) SetMode(ctx context.Context, provider, sessionID, mode string) error {
	if !ValidMode(provider, mode) {
		return errors.New("unknown permission mode")
	}
	if s == nil || s.DB == nil {
		return errors.New("no database")
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO composer_permission_modes (provider, session_id, mode, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(provider, session_id) DO UPDATE SET mode = excluded.mode, updated_at = excluded.updated_at`,
		provider, sessionID, mode, time.Now().Unix())
	return err
}

// StartMode is the mode a CLI start runs with: a new session takes the choice
// for new sessions, a resumed one its own (the default when it has none, so a
// choice made later for new sessions never reaches older ones). It answers ""
// for the default mode: the CLI then follows its own settings.
func (s *Store) StartMode(ctx context.Context, provider, sessionID string, resume bool) string {
	id := sessionID
	if !resume {
		id = newSession
	}
	m := s.Mode(ctx, provider, id)
	if m == ModeDefault {
		return ""
	}
	return m
}

// Started records the mode a new session runs with, so its next start (a
// resume) keeps it. The default needs no row.
func (s *Store) Started(ctx context.Context, provider, sessionID, mode string) {
	if mode == "" || sessionID == "" || !ValidMode(provider, mode) {
		return
	}
	_ = s.SetMode(ctx, provider, sessionID, mode)
}
