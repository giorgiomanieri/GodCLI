package sidebar

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/store"
)

// newStore opens a fresh database holding one transcript for each of ids (Claude sessions).
func newStore(t *testing.T, ids ...string) (*Store, *sql.DB) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, id := range ids {
		if _, err := db.Exec(`INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
			VALUES (?, 'claude', ?, 'C:\\work', ?, '', '', '', 0, 0, 0)`, id+".jsonl", id, id); err != nil {
			t.Fatal(err)
		}
	}
	return New(db), db
}

func ref(id string) Ref { return Ref{Provider: "claude", ID: id} }

func TestSetParent(t *testing.T) {
	type step struct{ child, parent string }
	cases := []struct {
		name  string
		setup []step
		do    step
		want  error
	}{
		{"simple", nil, step{"b", "a"}, nil},
		{"self", nil, step{"a", "a"}, ErrSelf},
		{"unknown parent", nil, step{"a", "zz"}, ErrNotFound},
		{"unknown child", nil, step{"zz", "a"}, ErrNotFound},
		{"direct cycle", []step{{"b", "a"}}, step{"a", "b"}, ErrCycle},
		{"deep cycle", []step{{"b", "a"}, {"c", "b"}}, step{"a", "c"}, ErrCycle},
		{"move to another parent", []step{{"c", "a"}}, step{"c", "b"}, nil},
		{"two levels", []step{{"b", "a"}}, step{"c", "b"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t, "a", "b", "c")
			ctx := context.Background()
			for _, st := range tc.setup {
				if err := s.SetParent(ctx, ref(st.child), ref(st.parent)); err != nil {
					t.Fatalf("setup %v: %v", st, err)
				}
			}
			err := s.SetParent(ctx, ref(tc.do.child), ref(tc.do.parent))
			if !errors.Is(err, tc.want) {
				t.Fatalf("SetParent = %v, want %v", err, tc.want)
			}
			if err != nil {
				return
			}
			parents, _ := s.parents(ctx)
			if parents[ref(tc.do.child)] != ref(tc.do.parent) {
				t.Fatalf("parent of %s = %v", tc.do.child, parents[ref(tc.do.child)])
			}
		})
	}
}

// depth is what the MCP server reads to bound its own nesting.
func depth(t *testing.T, db *sql.DB, id string) int {
	t.Helper()
	var d int
	if err := db.QueryRow("SELECT depth FROM more_nested_sessions WHERE provider = 'claude' AND session_id = ?", id).Scan(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDepthFollowsMovesAndUnnest(t *testing.T) {
	s, db := newStore(t, "a", "b", "c", "d")
	ctx := context.Background()
	for _, p := range [][2]string{{"c", "b"}, {"d", "c"}} {
		if err := s.SetParent(ctx, ref(p[0]), ref(p[1])); err != nil {
			t.Fatal(err)
		}
	}
	if depth(t, db, "c") != 1 || depth(t, db, "d") != 2 {
		t.Fatalf("depths c=%d d=%d", depth(t, db, "c"), depth(t, db, "d"))
	}
	// b goes under a: its whole family moves one level down.
	if err := s.SetParent(ctx, ref("b"), ref("a")); err != nil {
		t.Fatal(err)
	}
	if depth(t, db, "b") != 1 || depth(t, db, "c") != 2 || depth(t, db, "d") != 3 {
		t.Fatalf("after move b=%d c=%d d=%d", depth(t, db, "b"), depth(t, db, "c"), depth(t, db, "d"))
	}
	if err := s.Unnest(ctx, ref("b")); err != nil {
		t.Fatal(err)
	}
	if depth(t, db, "c") != 1 || depth(t, db, "d") != 2 {
		t.Fatalf("after unnest c=%d d=%d", depth(t, db, "c"), depth(t, db, "d"))
	}
	nests, _ := s.Nests(ctx)
	if len(nests) != 2 {
		t.Fatalf("nests = %v", nests)
	}
}

func TestTooDeep(t *testing.T) {
	ids := []string{"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9"}
	s, _ := newStore(t, ids...)
	ctx := context.Background()
	for i := 1; i <= MaxDepth; i++ {
		if err := s.SetParent(ctx, ref(ids[i]), ref(ids[i-1])); err != nil {
			t.Fatalf("level %d: %v", i, err)
		}
	}
	if err := s.SetParent(ctx, ref(ids[MaxDepth+1]), ref(ids[MaxDepth])); !errors.Is(err, ErrTooDeep) {
		t.Fatalf("SetParent past MaxDepth = %v", err)
	}
}

func TestColors(t *testing.T) {
	cases := []struct {
		path, color string
		want        error
		stored      string
	}{
		{"C:\\a", "blue", nil, "blue"},
		{"C:\\a", "", nil, ""},
		{"C:\\a", "magenta", ErrBadColor, ""},
		{"", "red", ErrNotFound, ""},
	}
	for _, tc := range cases {
		s, _ := newStore(t)
		ctx := context.Background()
		if tc.color == "" {
			_ = s.SetColor(ctx, tc.path, "red") // a colour to take away
		}
		if err := s.SetColor(ctx, tc.path, tc.color); !errors.Is(err, tc.want) {
			t.Fatalf("SetColor(%q, %q) = %v, want %v", tc.path, tc.color, err, tc.want)
		}
		got, err := s.ProjectColors(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got[tc.path] != tc.stored {
			t.Fatalf("colour of %q = %q, want %q", tc.path, got[tc.path], tc.stored)
		}
	}
}

func TestMainRepo(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "repo")
	wt := filepath.Join(main, ".claude", "worktrees", "feat")
	other := filepath.Join(root, "other")
	sub := filepath.Join(root, "sub")
	for _, d := range []string{filepath.Join(main, ".git", "worktrees", "feat"), wt, other, sub} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(main, ".git", "worktrees", "feat")+"\n"), 0o644)
	os.WriteFile(filepath.Join(sub, ".git"), []byte("gitdir: ../repo/.git/modules/sub\n"), 0o644) // a submodule
	cases := []struct {
		dir, want string
	}{
		{wt, main},
		{main, ""},
		{other, ""},
		{sub, ""},
	}
	for _, tc := range cases {
		if got := MainRepo(tc.dir); got != tc.want {
			t.Errorf("MainRepo(%s) = %q, want %q", tc.dir, got, tc.want)
		}
	}
	if m := Worktrees([]string{wt, other}); len(m) != 1 || m[wt] != main {
		t.Errorf("Worktrees = %v", m)
	}
}
