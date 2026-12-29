package chat

import (
	"context"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

// A session started from a handoff takes the old one's place, however long its CLI takes to
// write a transcript, and the old one is archived only then.
func TestHandoffSessionTakesTheOldPlace(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	every := takePlaceEvery
	takePlaceEvery = 10 * time.Millisecond
	defer func() { takePlaceEvery = every }()
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	get := func(q string, args ...any) (v string) {
		_ = db.QueryRowContext(ctx, q, args...).Scan(&v)
		return
	}
	exec("INSERT INTO session_prefs (provider, session_id, title, pinned_at) VALUES ('codex', 'old', 'Vista', 5)")
	exec("INSERT INTO row_icons (key, icon) VALUES ('session:codex:old', '🌍')")
	exec("INSERT INTO more_nested_sessions VALUES ('codex', 'old', 'claude', 'top', 1, 1), ('claude', 'kid', 'codex', 'old', 2, 1)")

	s := New(Config{DB: db})
	s.takePlace(key{"codex", "old"}, key{"claude", "new"})
	for q, want := range map[string]string{
		"SELECT title || pinned_at FROM session_prefs WHERE provider = 'claude' AND session_id = 'new'":                               "Vista5",
		"SELECT icon FROM row_icons WHERE key = 'session:claude:new'":                                                                 "🌍",
		"SELECT parent_session_id || depth FROM more_nested_sessions WHERE provider = 'claude' AND session_id = 'new'":                "top1",
		"SELECT parent_provider || parent_session_id || depth FROM more_nested_sessions WHERE provider = 'claude' AND session_id = 'kid'": "claudenew2",
	} {
		if got := get(q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	archived := func() bool {
		return get("SELECT COALESCE(archived_at, '') FROM session_prefs WHERE provider = 'codex' AND session_id = 'old'") != ""
	}
	time.Sleep(80 * time.Millisecond)
	if archived() {
		t.Fatal("archived before the new session exists")
	}
	exec("INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size) VALUES ('n.jsonl', 'claude', 'new', 'C:/p', 'x', '', '', '', 0, 0, 0)")
	for i := 0; i < 200 && !archived(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !archived() {
		t.Fatal("the old session was not archived")
	}
	if get("SELECT COALESCE(archived_at, '') FROM session_prefs WHERE provider = 'claude' AND session_id = 'new'") != "" {
		t.Fatal("the new session was archived too")
	}
}
