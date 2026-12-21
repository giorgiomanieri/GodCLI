package projshare

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestRenameFolder(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "") // the test folder is under it
	t.Setenv("APPDATA", "")
	root := t.TempDir()
	acct := filepath.Join(root, "acct")
	proj := filepath.Join(root, "work", "shop")
	sub := filepath.Join(proj, "api")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	enc := func(p string) string { return encodeCwd.ReplaceAllString(p, "-") }
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	jsonPath := func(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }
	t1 := filepath.Join(acct, "projects", enc(proj), "a.jsonl")
	t2 := filepath.Join(acct, "projects", enc(sub), "b.jsonl")
	write(t1, `{"cwd":"`+jsonPath(proj)+`"}`+"\n")
	write(t2, `{"cwd":"`+jsonPath(sub)+`"}`+"\n")
	for _, x := range [][3]string{{t1, "a", proj}, {t2, "b", sub}} {
		if _, err := db.Exec(`INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size) VALUES (?, 'claude', ?, ?, '', '', '', '', 0, 1, 1)`, x[0], x[1], x[2]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO project_prefs (path, name, pinned_at) VALUES (?, 'Negozio', 5)`, proj); err != nil {
		t.Fatal(err)
	}
	to, err := RenameFolder(ctx, db, proj, "negozio")
	if err != nil {
		t.Fatal(err)
	}
	if to != filepath.Join(root, "work", "negozio") {
		t.Fatalf("to %s", to)
	}
	if _, err := os.Stat(filepath.Join(to, "api")); err != nil {
		t.Fatal("folder not renamed")
	}
	n1 := filepath.Join(acct, "projects", enc(to), "a.jsonl")
	b, err := os.ReadFile(n1)
	if err != nil || !strings.Contains(string(b), jsonPath(to)) {
		t.Fatalf("transcript %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(acct, "projects", enc(filepath.Join(to, "api")), "b.jsonl")); err != nil {
		t.Fatal("subfolder transcripts not moved")
	}
	var path, name string
	var pinned int
	if err := db.QueryRow(`SELECT path, name, pinned_at FROM project_prefs`).Scan(&path, &name, &pinned); err != nil || path != to || name != "" || pinned != 5 {
		t.Fatalf("prefs %s %q %d %v", path, name, pinned, err)
	}
	var cwd string
	_ = db.QueryRow(`SELECT cwd FROM transcripts WHERE path = ?`, n1).Scan(&cwd)
	if cwd != to {
		t.Fatalf("transcripts row %q", cwd)
	}
	if _, err := RenameFolder(ctx, db, to, "a/b"); err != ErrBadFolderName {
		t.Fatalf("bad name: %v", err)
	}
	if _, err := RenameFolder(ctx, db, filepath.VolumeName(root)+string(filepath.Separator), "x"); err != ErrSystemFolder {
		t.Fatalf("root: %v", err)
	}
}
