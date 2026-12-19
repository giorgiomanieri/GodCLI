package store

import (
	"testing"
)

func TestMigrationsAndSearchTable(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("user_version %d, want %d: %v", v, len(migrations), err)
	}
	for _, table := range []string{"session_prefs", "project_prefs", "search_text", "search_files"} {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name = ?", table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("table %s: %d %v", table, n, err)
		}
	}
	// The search ignores accents and case, and finds prefixes.
	if _, err := db.Exec("INSERT INTO search_text (provider, session_id, path, title, body) VALUES ('claude', 's', 'p', 'Titolo', 'La Modalità scura è attiva')"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM search_text WHERE search_text MATCH '"modalita"* "SCUR"*'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("accent-free prefix search: %d %v", n, err)
	}
	db.Close()
	// Opening again applies nothing twice.
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT COUNT(*) FROM search_text").Scan(&n); err != nil || n != 1 {
		t.Fatalf("reopened: %d %v", n, err)
	}
}
