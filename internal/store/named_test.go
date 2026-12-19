package store

import "testing"

func TestNamedMigrationsRunOnce(t *testing.T) {
	Register("zz-test-001", `CREATE TABLE zz_test (id INTEGER PRIMARY KEY)`)
	defer func() { namedMu.Lock(); delete(named, "zz-test-001"); namedMu.Unlock() }()
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO zz_test (id) VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(dir) // a second run must not try to create the table again
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM zz_test`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows %d, %v", n, err)
	}
}
