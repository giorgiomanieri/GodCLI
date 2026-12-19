package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/settings"
	"github.com/giorgiomanieri/godcli/internal/store"
)

const codecliSchema = `
CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT, password_hash TEXT);
CREATE TABLE api_keys (id INTEGER PRIMARY KEY, user_id INTEGER, key_name TEXT, api_key TEXT);
CREATE TABLE projects (project_id TEXT PRIMARY KEY, project_path TEXT UNIQUE, custom_project_name TEXT, isStarred BOOLEAN DEFAULT 0, isArchived BOOLEAN DEFAULT 0);
CREATE TABLE sessions (session_id TEXT PRIMARY KEY, provider TEXT NOT NULL DEFAULT 'claude', provider_session_id TEXT, custom_name TEXT,
	project_path TEXT, moved_to_project_path TEXT, isArchived BOOLEAN DEFAULT 0);
CREATE TABLE session_pins (pin_id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER, session_id TEXT);
CREATE TABLE scheduled_messages (id TEXT PRIMARY KEY, user_id INTEGER, session_id TEXT, content TEXT, options TEXT DEFAULT '{}',
	scheduled_for DATETIME NOT NULL, status TEXT NOT NULL DEFAULT 'pending');
CREATE TABLE notification_channel_endpoints (id INTEGER PRIMARY KEY, user_id INTEGER, channel TEXT, endpoint_id TEXT, label TEXT, metadata_json TEXT);
CREATE TABLE user_preferences (user_id INTEGER, preference_key TEXT, preference_value TEXT, PRIMARY KEY (user_id, preference_key));
CREATE TABLE provider_models (id INTEGER PRIMARY KEY, provider TEXT, model_id TEXT, model_name TEXT);
CREATE TABLE paired_phones (id TEXT PRIMARY KEY, key_hash TEXT);
CREATE TABLE app_config (key TEXT PRIMARY KEY, value TEXT);
`

type env struct {
	svc     *Service
	db      *sql.DB
	user    int64
	src     string // the install folder (with .env)
	dbPath  string
	project string // a folder added by hand
	now     time.Time
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// fakeSource writes a CodeCLI install folder: .env and server/database/auth.db.
func fakeSource(t *testing.T, root string, now time.Time, added string) string {
	t.Helper()
	dbDir := filepath.Join(root, "server", "database")
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "auth.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec(t, db, codecliSchema)
	proj := filepath.Join(root, "work")
	exec(t, db, "INSERT INTO users (username, password_hash) VALUES ('me', 'secret-hash')")
	exec(t, db, "INSERT INTO api_keys (user_id, key_name, api_key) VALUES (1, 'k', 'ck_plaintextkey')")
	exec(t, db, "INSERT INTO projects VALUES ('p1', ?, 'Il mio lavoro', 1, 0), ('p2', ?, '', 0, 0), ('p3', ?, NULL, 0, 1), ('p4', ?, NULL, 0, 0)",
		proj, added, filepath.Join(root, "old"), filepath.Join(root, "missing"))
	exec(t, db, `INSERT INTO sessions (session_id, provider, provider_session_id, custom_name, project_path, isArchived) VALUES
		('app-1', 'claude', 'c-1', '  Refactor   del server ', ?, 0),
		('app-2', 'codex', 'x-2', NULL, ?, 1),
		('app-3', 'claude', NULL, 'Senza id del provider', ?, 0),
		('app-4', 'gemini', 'g-4', 'Agente sconosciuto', ?, 0),
		('app-5', 'claude', '../evil', 'Id con percorso', ?, 0)`, proj, proj, proj, proj, proj)
	exec(t, db, "INSERT INTO session_pins (user_id, session_id) VALUES (1, 'app-2'), (1, 'app-1')")
	future := now.Add(2 * time.Hour).UTC().Format("2006-01-02 15:04:05")
	past := now.Add(-2 * time.Hour).UTC().Format("2006-01-02 15:04:05")
	exec(t, db, `INSERT INTO scheduled_messages (id, user_id, session_id, content, scheduled_for, status) VALUES
		('m1', 1, 'app-1', 'Continua il lavoro', ?, 'pending'),
		('m2', 1, 'app-1', 'Già passato', ?, 'pending'),
		('m3', 1, 'app-1', 'Già inviato', ?, 'sent'),
		('m4', 1, 'missing', 'Sessione sparita', ?, 'pending')`, future, past, future, future)
	exec(t, db, `INSERT INTO notification_channel_endpoints (user_id, channel, endpoint_id, label, metadata_json) VALUES
		(1, 'webhook', 'w1', 'Automazione', '{"url":"https://hooks.example.com/run","secret":"whsec_old"}'),
		(1, 'webhook', 'w2', 'Metadati', '{"url":"http://169.254.169.254/latest"}'),
		(1, 'push', 'p1', 'Telefono', '{"url":"https://push.example.com"}')`)
	exec(t, db, `INSERT INTO user_preferences VALUES
		(1, 'appearance', '{"palette":"notte","accent":"#AA3366","fonts":{"ui":{"family":"IBM Plex Sans","size":15},"chat":{"family":"Inter","size":16},"terminal":{"family":"Cascadia Code","size":13}}}'),
		(1, 'userLanguage', '"fr"'),
		(1, 'theme', '"dark"')`)
	exec(t, db, "INSERT INTO provider_models (provider, model_id, model_name) VALUES ('claude', 'x', 'X')")
	exec(t, db, "INSERT INTO paired_phones VALUES ('ph', 'hash')")
	envText := "# CodeCLI\nVOICE_API_BASE_URL=http://127.0.0.1:8000/v1/\nVOICE_API_KEY=\"sk-voice-secret\"\nVOICE_TTS_VOICE=nova\nJWT_SECRET=never-read\n"
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(envText), 0o600); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func newEnv(t *testing.T) *env {
	t.Helper()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	home := t.TempDir()
	root := filepath.Join(home, "CodeCLI")
	added := filepath.Join(root, "added-by-hand")
	for _, d := range []string{added, filepath.Join(root, "work"), filepath.Join(root, "old")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := fakeSource(t, root, now, added)
	dataDir := filepath.Join(t.TempDir(), ".godcli")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	res, err := db.Exec("INSERT INTO users (username, password_hash, created_at) VALUES ('owner', 'x', 0)")
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := res.LastInsertId()
	svc := New(db, dataDir)
	svc.Home, svc.AppData = home, ""
	svc.Now = func() time.Time { return now }
	return &env{svc: svc, db: db, user: uid, src: root, dbPath: dbPath, project: added, now: now}
}

func counts(r Report) map[string]Count {
	out := map[string]Count{}
	for _, c := range r.Categories {
		out[c.ID] = c
	}
	return out
}

func fileSum(t *testing.T, p string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func one[T any](t *testing.T, db *sql.DB, q string, args ...any) T {
	t.Helper()
	var v T
	if err := db.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func TestPreviewWritesNothing(t *testing.T) {
	e := newEnv(t)
	rep, err := e.svc.Preview(context.Background(), e.user, e.src)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Applied || rep.Source.Kind != KindCodeCLI {
		t.Fatalf("applied %v kind %q", rep.Applied, rep.Source.Kind)
	}
	c := counts(rep)
	want := map[string][2]int{
		CatTitles: {3, 3}, CatPins: {3, 3}, CatArchived: {2, 2}, CatProjects: {2, 2}, CatAppearance: {6, 5},
		CatLanguage: {1, 1}, CatScheduled: {1, 1}, CatWebhooks: {1, 1}, CatVoice: {1, 1},
	}
	for id, w := range want {
		if c[id].Found != w[0] || c[id].New != w[1] {
			t.Errorf("%s: found %d new %d, want %v", id, c[id].Found, c[id].New, w)
		}
	}
	if rep.Language != "fr" {
		t.Errorf("language %q", rep.Language)
	}
	for _, table := range []string{"session_prefs", "project_prefs", "more_added_projects", "extras_scheduled", "extras_webhooks", "extras_voice", "user_settings", "importer_ledger"} {
		if n := one[int](t, e.db, "SELECT COUNT(*) FROM "+table); n != 0 {
			t.Errorf("preview wrote %d rows in %s", n, table)
		}
	}
	ids := []string{}
	for _, l := range rep.ListOnly {
		ids = append(ids, l.ID)
	}
	if !slices.Equal(ids, []string{ListAPIKeys, ListModels}) {
		t.Errorf("list only %v", ids)
	}
}

func TestImportAllThenAgain(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	before := fileSum(t, e.dbPath)
	info, _ := os.Stat(e.dbPath)
	// GodCLI's own choice wins over the source's.
	exec(t, e.db, "INSERT INTO session_prefs (provider, session_id, title) VALUES ('claude', 'c-1', 'Mio titolo')")

	rep, err := e.svc.Import(ctx, e.user, e.src, Categories)
	if err != nil {
		t.Fatal(err)
	}
	c := counts(rep)
	if c[CatTitles].New != 2 || c[CatScheduled].New != 1 || c[CatWebhooks].New != 1 || c[CatVoice].New != 1 || c[CatProjects].New != 2 {
		t.Fatalf("first import %+v", rep.Categories)
	}
	if got := one[string](t, e.db, "SELECT title FROM session_prefs WHERE provider = 'claude' AND session_id = 'c-1'"); got != "Mio titolo" {
		t.Errorf("own title overwritten: %q", got)
	}
	if got := one[string](t, e.db, "SELECT name FROM project_prefs WHERE path = ?", filepath.Join(e.src, "work")); got != "Il mio lavoro" {
		t.Errorf("project name %q", got)
	}
	if n := one[int](t, e.db, "SELECT COUNT(*) FROM session_prefs WHERE pinned_at IS NOT NULL"); n != 2 {
		t.Errorf("pinned sessions %d", n)
	}
	// The pin made last in CodeCLI (app-1) is on top.
	if a, b := one[int64](t, e.db, "SELECT pinned_at FROM session_prefs WHERE session_id = 'c-1'"), one[int64](t, e.db, "SELECT pinned_at FROM session_prefs WHERE session_id = 'x-2'"); a <= b {
		t.Errorf("pin order %d %d", a, b)
	}
	if n := one[int](t, e.db, "SELECT COUNT(*) FROM session_prefs WHERE archived_at IS NOT NULL AND provider = 'codex' AND session_id = 'x-2'"); n != 1 {
		t.Error("archived session missing")
	}
	if n := one[int](t, e.db, "SELECT COUNT(*) FROM session_prefs WHERE session_id IN ('g-4', '../evil')"); n != 0 {
		t.Errorf("unknown agents or bad ids imported: %d", n)
	}
	if n := one[int](t, e.db, "SELECT COUNT(*) FROM more_added_projects WHERE path IN (?, ?)", e.project, filepath.Join(e.src, "old")); n != 2 {
		t.Errorf("added projects %d", n)
	}
	var due int64
	var cwd, text string
	if err := e.db.QueryRow("SELECT due_at, cwd, text FROM extras_scheduled WHERE status = 'pending' AND session_id = 'c-1'").Scan(&due, &cwd, &text); err != nil {
		t.Fatal(err)
	}
	if due != e.now.Add(2*time.Hour).UnixMilli() || cwd != filepath.Join(e.src, "work") || text != "Continua il lavoro" {
		t.Errorf("scheduled %d %q %q", due, cwd, text)
	}
	var secret string
	var active int
	if err := e.db.QueryRow("SELECT secret, active FROM extras_webhooks WHERE url = 'https://hooks.example.com/run'").Scan(&secret, &active); err != nil {
		t.Fatal(err)
	}
	if active != 0 || secret == "whsec_old" || !strings.HasPrefix(secret, "whsec_") {
		t.Errorf("webhook active %d secret kept %v", active, secret == "whsec_old")
	}
	if got := one[string](t, e.db, "SELECT base_url FROM extras_voice"); got != "http://127.0.0.1:8000/v1" {
		t.Errorf("voice url %q", got)
	}
	st := settings.Parse([]byte(one[string](t, e.db, "SELECT data FROM user_settings")))
	a := st.Appearance
	if a.Theme != "dark" || a.Palette != "night" || a.Accent != "#aa3366" || a.UIFont != "plex-sans" || a.MonoFont != "cascadia" || a.TextSize != 15 {
		t.Errorf("appearance %+v", a)
	}
	// No secret of the source in the answer.
	out, _ := json.Marshal(rep)
	for _, s := range []string{"sk-voice-secret", "whsec_old", "ck_plaintextkey", "secret-hash", "never-read"} {
		if bytes.Contains(out, []byte(s)) {
			t.Errorf("answer carries %q", s)
		}
	}
	if rep.Voice == nil || !rep.Voice.HasKey || rep.Voice.Host != "127.0.0.1:8000" {
		t.Errorf("voice info %+v", rep.Voice)
	}

	// Again: nothing new, nothing doubled.
	again, err := e.svc.Import(ctx, e.user, e.src, Categories)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range again.Categories {
		if c.New != 0 && c.ID != CatLanguage {
			t.Errorf("second import added %d to %s", c.New, c.ID)
		}
	}
	for table, want := range map[string]int{"extras_scheduled": 1, "extras_webhooks": 1, "more_added_projects": 2, "extras_voice": 1} {
		if n := one[int](t, e.db, "SELECT COUNT(*) FROM "+table); n != want {
			t.Errorf("%s has %d rows", table, n)
		}
	}
	// A deleted imported message does not come back.
	exec(t, e.db, "DELETE FROM extras_scheduled")
	third, _ := e.svc.Import(ctx, e.user, e.src, []string{CatScheduled})
	if counts(third)[CatScheduled].New != 0 {
		t.Error("deleted scheduled message imported again")
	}

	// The source was only read: same bytes, same time, nothing new next to it.
	if fileSum(t, e.dbPath) != before {
		t.Error("source database changed")
	}
	if info2, _ := os.Stat(e.dbPath); !info2.ModTime().Equal(info.ModTime()) {
		t.Error("source database touched")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(e.dbPath + s); err == nil {
			t.Errorf("%s created next to the source", s)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(e.svc.DataDir, "import-*")); len(left) != 0 {
		t.Errorf("temporary copies left: %v", left)
	}
}

func TestOnlyChosenCategories(t *testing.T) {
	e := newEnv(t)
	rep, err := e.svc.Import(context.Background(), e.user, e.dbPath, []string{CatTitles})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Categories) != 1 || rep.Categories[0].ID != CatTitles {
		t.Fatalf("%+v", rep.Categories)
	}
	if rep.Source.EnvFile != "" {
		t.Error("a database file has no .env")
	}
	if n := one[int](t, e.db, "SELECT COUNT(*) FROM extras_scheduled"); n != 0 {
		t.Error("scheduled imported without being chosen")
	}
	if n := one[int](t, e.db, "SELECT COUNT(*) FROM session_prefs WHERE pinned_at IS NOT NULL OR archived_at IS NOT NULL"); n != 0 {
		t.Error("pins or archive imported without being chosen")
	}
	for _, bad := range [][]string{nil, {}, {"users"}, {CatTitles, "passwords"}} {
		if _, err := e.svc.Import(context.Background(), e.user, e.dbPath, bad); !errors.Is(err, ErrCategory) {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

func TestResolveRefusals(t *testing.T) {
	e := newEnv(t)
	notDB := filepath.Join(t.TempDir(), "notes.db")
	os.WriteFile(notDB, []byte("not a database at all, just text"), 0o600)
	otherDB := filepath.Join(t.TempDir(), "other.db")
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(otherDB))
	exec(t, db, "CREATE TABLE things (id INTEGER)")
	db.Close()
	for _, c := range []struct {
		path string
		want error
	}{
		{"", ErrPath},
		{"relative\\auth.db", ErrPath},
		{`\\server\share\auth.db`, ErrPath},
		{"//server/share/auth.db", ErrPath},
		{"C:\\x\x00y", ErrPath},
		{filepath.Join(t.TempDir(), "nothing-here"), ErrNotFound},
		{t.TempDir(), ErrNotFound},
		{notDB, ErrInvalid},
		{e.svc.DataDir, ErrOwnData},
		{filepath.Join(e.svc.DataDir, "godcli.db"), ErrOwnData},
	} {
		if _, err := e.svc.Resolve(c.path); !errors.Is(err, c.want) {
			t.Errorf("%q: %v, want %v", c.path, err, c.want)
		}
	}
	if _, err := e.svc.Preview(context.Background(), e.user, otherDB); !errors.Is(err, ErrInvalid) {
		t.Errorf("a database of something else: %v", err)
	}
}

func TestDetectStandardFolders(t *testing.T) {
	e := newEnv(t)
	if got := e.svc.Detect(); len(got) != 0 {
		t.Fatalf("found %v in an empty home", got)
	}
	// A CloudCLI data folder: no paired_phones table.
	cloud := filepath.Join(e.svc.Home, ".cloudcli")
	os.MkdirAll(cloud, 0o700)
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(cloud, "auth.db")))
	exec(t, db, "CREATE TABLE users (id INTEGER PRIMARY KEY); CREATE TABLE sessions (session_id TEXT PRIMARY KEY, custom_name TEXT)")
	exec(t, db, "INSERT INTO sessions VALUES ('s1', 'Vecchio nome')")
	db.Close()
	got := e.svc.Detect()
	if len(got) != 1 || got[0].Kind != KindCloudCLI || !got[0].Standard {
		t.Fatalf("%+v", got)
	}
	rep, err := e.svc.Import(context.Background(), e.user, got[0].Path, []string{CatTitles})
	if err != nil {
		t.Fatal(err)
	}
	// An old table without provider: Claude.
	if counts(rep)[CatTitles].New != 1 || one[string](t, e.db, "SELECT provider FROM session_prefs") != "claude" {
		t.Errorf("%+v", rep.Categories)
	}
}

func TestBusy(t *testing.T) {
	e := newEnv(t)
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	if _, err := e.svc.Preview(context.Background(), e.user, e.src); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}

func TestParseTime(t *testing.T) {
	for _, s := range []string{"2026-12-19 12:00:00", "2026-12-19T12:00:00Z", "2026-12-19T12:00:00.000Z", "2026-12-19T13:00:00+01:00"} {
		got, ok := parseTime(s)
		if !ok || !got.Equal(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)) {
			t.Errorf("%q: %v %v", s, got, ok)
		}
	}
	if _, ok := parseTime("domani"); ok {
		t.Error("nonsense parsed")
	}
}
