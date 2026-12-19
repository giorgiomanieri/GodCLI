// Package store opens GodCLI's SQLite database and keeps its schema current.
package store

import (
	"database/sql"
	"fmt"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registered as "sqlite"
)

// migrations are applied in order; the database's user_version is how many ran.
// Never edit one that has shipped: add a new one.
var migrations = []string{
	`CREATE TABLE users (
		id INTEGER PRIMARY KEY,
		username TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE auth_sessions (
		token_hash BLOB PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL,
		label TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX auth_sessions_expiry ON auth_sessions(expires_at);`,
	`CREATE TABLE transcripts (
		path TEXT PRIMARY KEY,
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		cwd TEXT NOT NULL,
		title TEXT NOT NULL,
		first_ts TEXT NOT NULL,
		last_ts TEXT NOT NULL,
		model TEXT NOT NULL,
		subagent INTEGER NOT NULL,
		mtime_ns INTEGER NOT NULL,
		size INTEGER NOT NULL
	);
	CREATE INDEX transcripts_cwd ON transcripts(cwd, last_ts);
	CREATE INDEX transcripts_session ON transcripts(provider, session_id);`,
	// A conversation that goes on in another session: after /clear, or moved to the other agent.
	`CREATE TABLE session_links (
		from_provider TEXT NOT NULL,
		from_id TEXT NOT NULL,
		to_provider TEXT NOT NULL,
		to_id TEXT NOT NULL,
		reason TEXT NOT NULL,
		at INTEGER NOT NULL,
		PRIMARY KEY (from_provider, from_id, to_provider, to_id)
	);
	CREATE INDEX session_links_to ON session_links(to_provider, to_id);`,
	`CREATE TABLE paired_phones (
		id            TEXT PRIMARY KEY,
		user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name          TEXT NOT NULL,
		key_hash      BLOB NOT NULL UNIQUE,
		created_at    INTEGER NOT NULL,
		last_seen_at  INTEGER,
		push_endpoint TEXT,
		push_p256dh   TEXT,
		push_auth     TEXT,
		can_dismiss   INTEGER NOT NULL DEFAULT 0
	)`,
	// What the user chose for sessions and projects (title, pin, archive), and the text search:
	// search_text holds the words of each transcript, search_files which version of a file it holds.
	`CREATE TABLE session_prefs (
		provider    TEXT NOT NULL,
		session_id  TEXT NOT NULL,
		title       TEXT NOT NULL DEFAULT '',
		pinned_at   INTEGER,
		archived_at INTEGER,
		PRIMARY KEY (provider, session_id)
	);
	CREATE TABLE project_prefs (
		path        TEXT PRIMARY KEY,
		name        TEXT NOT NULL DEFAULT '',
		pinned_at   INTEGER,
		archived_at INTEGER
	);
	CREATE VIRTUAL TABLE search_text USING fts5(
		provider UNINDEXED, session_id UNINDEXED, path UNINDEXED, title, body,
		tokenize = 'unicode61 remove_diacritics 2'
	);
	CREATE TABLE search_files (
		path       TEXT PRIMARY KEY,
		provider   TEXT NOT NULL,
		session_id TEXT NOT NULL,
		mtime_ns   INTEGER NOT NULL,
		size       INTEGER NOT NULL,
		doc_id     INTEGER NOT NULL
	);
	CREATE INDEX search_files_session ON search_files(provider, session_id);`,
	// The user's settings (docs/SETTINGS.md), one JSON object per user.
	`CREATE TABLE user_settings (
		user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		data       TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
}

// Open opens (or creates) godcli.db in dataDir and applies pending migrations.
func Open(dataDir string) (*sql.DB, error) {
	path := filepath.Join(dataDir, "godcli.db")
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// SQLite serialises writers; one connection avoids "database is locked" and keeps memory low.
	db.SetMaxOpenConns(1)
	err = migrate(db)
	if err == nil {
		err = migrateNamed(db)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
