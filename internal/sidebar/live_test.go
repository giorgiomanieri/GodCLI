package sidebar

import (
	"context"
	"reflect"
	"testing"
)

func TestLive(t *testing.T) {
	ev := func(s string) []byte { return []byte(s) }
	cases := []struct {
		name   string
		events []string
		want   map[string]string
	}{
		{"working", []string{`{"type":"activity","provider":"claude","sessionId":"a","state":"working"}`}, map[string]string{"a": "working"}},
		{"waiting then idle", []string{
			`{"type":"activity","provider":"claude","sessionId":"a","state":"waiting"}`,
			`{"type":"activity","provider":"claude","sessionId":"a","state":"idle"}`,
		}, map[string]string{"a": "idle"}},
		{"closed forgets", []string{
			`{"type":"activity","provider":"claude","sessionId":"a","state":"working"}`,
			`{"type":"activity","provider":"claude","sessionId":"a","state":"idle","closed":true}`,
		}, map[string]string{}},
		{"started is idle", []string{`{"type":"session_started","provider":"claude","sessionId":"b","terminalId":"t"}`}, map[string]string{"b": "idle"}},
		{"started keeps a known state", []string{
			`{"type":"activity","provider":"claude","sessionId":"b","state":"working"}`,
			`{"type":"session_started","provider":"claude","sessionId":"b","terminalId":"t"}`,
		}, map[string]string{"b": "working"}},
		{"clear moves the state", []string{
			`{"type":"activity","provider":"claude","sessionId":"a","state":"working"}`,
			`{"type":"session_started","provider":"claude","sessionId":"b","previousSessionId":"a","reason":"clear"}`,
		}, map[string]string{"b": "working"}},
		{"bogus ignored", []string{
			`not json`,
			`{"type":"activity","provider":"claude","sessionId":"","state":"working"}`,
			`{"type":"activity","provider":"claude","sessionId":"a","state":"dancing"}`,
		}, map[string]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := NewLive()
			for _, e := range tc.events {
				l.Handle(ev(e))
			}
			got := map[string]string{}
			for _, s := range l.Snapshot(context.Background(), nil) {
				got[s.ID] = s.State
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLiveSnapshotCwd(t *testing.T) {
	_, db := newStore(t, "a")
	l := NewLive()
	l.Handle([]byte(`{"type":"activity","provider":"claude","sessionId":"a","state":"working"}`))
	l.Handle([]byte(`{"type":"activity","provider":"claude","sessionId":"new","state":"working"}`))
	got := l.Snapshot(context.Background(), db)
	if len(got) != 2 || got[0].ID != "a" || got[0].Cwd != `C:\\work` || got[1].Cwd != "" {
		t.Fatalf("snapshot = %+v", got)
	}
}

func TestFavourites(t *testing.T) {
	s, db := newStore(t, "a", "b", "c")
	for _, q := range []string{
		`INSERT INTO session_prefs (provider, session_id, pinned_at) VALUES ('claude', 'a', 1)`,
		`INSERT INTO session_prefs (provider, session_id, pinned_at, archived_at) VALUES ('claude', 'b', 2, 3)`,
		`INSERT INTO session_prefs (provider, session_id, title) VALUES ('claude', 'c', 'x')`,
		`INSERT INTO session_prefs (provider, session_id, pinned_at) VALUES ('claude', 'gone', 4)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Favourites(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Favourite{{Ref: ref("a"), Cwd: `C:\\work`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
