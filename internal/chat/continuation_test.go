package chat

import (
	"context"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/store"
)

// A conversation handed to a new session (switch) that then moved to another
// account goes on in the last one: "Continue in" must open that, not the
// session left behind in the middle.
func TestLinksFollowTheConversationToItsLiveSession(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(Config{DB: db})
	s.link(key{"claude", "old"}, key{"claude", "mid"}, "switch")
	s.link(key{"claude", "mid"}, key{"claude", "fork"}, "fork")
	s.link(key{"claude", "mid"}, key{"claude", "new"}, "account")
	s.link(key{"claude", "new"}, key{"claude", "newer"}, "clear")
	_, next, err := s.Links(context.Background(), "claude", "old")
	if err != nil || len(next) != 1 {
		t.Fatalf("next %+v %v", next, err)
	}
	if next[0].SessionID != "newer" || next[0].Reason != "switch" {
		t.Fatalf("next %+v: want the live session newer, reason switch", next[0])
	}
	// A fork is another conversation: it is not followed.
	_, next, _ = s.Links(context.Background(), "claude", "mid")
	ids := map[string]bool{}
	for _, l := range next {
		ids[l.SessionID] = true
	}
	if !ids["fork"] || !ids["newer"] || len(next) != 2 {
		t.Fatalf("next of mid %+v", next)
	}
}

// After the copy to another account the conversation keeps its name, even when
// it never had one of the user's own: Claude names the copy "<last prompt> (Branch)".
func TestCarryOnKeepsTheTitle(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	exec := func(q string, args ...any) {
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	row := "INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size) VALUES (?, 'claude', ?, 'C:/p', ?, '', ?, '', 0, 0, 0)"
	exec(row, "a.jsonl", "old", "Passaggio account GodCLI", "2026-12-21T10:00:00Z")
	exec(row, "b.jsonl", "new", "si (Branch)", "2026-12-21T11:00:00Z")
	exec(row, "c.jsonl", "old2", "Titolo del transcript", "2026-12-21T10:00:00Z")
	exec("INSERT INTO session_prefs (provider, session_id, title, pinned_at) VALUES ('claude', 'old2', '', 5)")
	exec(row, "d.jsonl", "old3", "Titolo del transcript", "2026-12-21T10:00:00Z")
	exec("INSERT INTO session_prefs (provider, session_id, title) VALUES ('claude', 'old3', 'Scelto da me')")

	s := New(Config{DB: db})
	title := func(id string) (t string, pinned int64) {
		_ = db.QueryRowContext(ctx, "SELECT title, COALESCE(pinned_at, 0) FROM session_prefs WHERE provider = 'claude' AND session_id = ?", id).Scan(&t, &pinned)
		return
	}
	s.carryOn(key{"claude", "old"}, key{"claude", "new"})
	if got, _ := title("new"); got != "Passaggio account GodCLI" {
		t.Fatalf("no prefs: title %q", got)
	}
	s.carryOn(key{"claude", "old2"}, key{"claude", "new2"})
	if got, pinned := title("new2"); got != "Titolo del transcript" || pinned != 5 {
		t.Fatalf("pinned, no title: %q %d", got, pinned)
	}
	s.carryOn(key{"claude", "old3"}, key{"claude", "new3"})
	if got, _ := title("new3"); got != "Scelto da me" {
		t.Fatalf("own title: %q", got)
	}
	// After /clear, again and again, the name and the icon stay.
	exec("INSERT INTO row_icons (key, icon) VALUES ('session:claude:new3', '🚀')")
	s.keepTitle(ctx, key{"claude", "new3"}, key{"claude", "cleared"})
	s.keepTitle(ctx, key{"claude", "cleared"}, key{"claude", "cleared2"})
	s.keepTitle(ctx, key{"claude", "old"}, key{"claude", "cleared3"})
	if a, _ := title("cleared2"); a != "Scelto da me" {
		t.Fatalf("cleared twice: %q", a)
	}
	if a, _ := title("cleared3"); a != "Passaggio account GodCLI" {
		t.Fatalf("cleared, transcript title: %q", a)
	}
	var icon string
	_ = db.QueryRowContext(ctx, "SELECT icon FROM row_icons WHERE key = 'session:claude:cleared2'").Scan(&icon)
	if icon != "🚀" {
		t.Fatalf("icon %q", icon)
	}
}
