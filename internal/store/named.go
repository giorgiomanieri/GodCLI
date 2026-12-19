package store

import (
	"database/sql"
	"fmt"
	"sort"
	"sync"
)

// Named migrations let each block of features keep its schema in its own file:
//
//	func init() { store.Register("workspace-001-recent-files", `CREATE TABLE ...`) }
//
// They run after the numbered migrations, in name order, each once; a name, once
// shipped, never changes and its SQL is never edited (add a new name instead).
var (
	namedMu sync.Mutex
	named   = map[string]string{}
)

// Register adds a named migration. Call it from an init function.
func Register(name, sqlText string) {
	namedMu.Lock()
	defer namedMu.Unlock()
	if _, dup := named[name]; dup {
		panic("store: migration registered twice: " + name)
	}
	named[name] = sqlText
}

func migrateNamed(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS named_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("named migrations: %w", err)
	}
	namedMu.Lock()
	names := make([]string, 0, len(named))
	for n := range named {
		names = append(names, n)
	}
	namedMu.Unlock()
	sort.Strings(names)
	for _, n := range names {
		var one int
		err := db.QueryRow(`SELECT 1 FROM named_migrations WHERE name = ?`, n).Scan(&one)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(named[n]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", n, err)
		}
		if _, err := tx.Exec(`INSERT INTO named_migrations (name, applied_at) VALUES (?, strftime('%s','now'))`, n); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
