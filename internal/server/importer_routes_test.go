package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/store"
)

type importEnv struct {
	h       http.Handler
	cookie  string
	userID  int64
	dataDir string
	source  string
}

func newImportEnv(t *testing.T) *importEnv {
	t.Helper()
	dataDir := t.TempDir()
	db, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := auth.New(db)
	user, err := svc.Register(context.Background(), "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	token, _ := svc.OpenSession(context.Background(), user.ID, "test")
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	registerImporter(mux, a, Deps{DB: db, DataDir: dataDir})

	// A fake CodeCLI data folder in a temporary place.
	src := filepath.Join(t.TempDir(), ".codecli")
	os.MkdirAll(src, 0o700)
	sdb, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(src, "auth.db")))
	for _, q := range []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT, password_hash TEXT)",
		"CREATE TABLE paired_phones (id TEXT PRIMARY KEY)",
		"CREATE TABLE sessions (session_id TEXT PRIMARY KEY, provider TEXT, provider_session_id TEXT, custom_name TEXT, project_path TEXT, isArchived INTEGER)",
		"INSERT INTO sessions VALUES ('a', 'claude', 'c-1', 'Nome importato', 'C:\\work', 1)",
	} {
		if _, err := sdb.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	sdb.Close()
	return &importEnv{h: secure(sameOrigin(mux)), cookie: SessionCookie + "=" + token, userID: user.ID, dataDir: dataDir, source: src}
}

func (e *importEnv) req(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	h := map[string]string{"Origin": "http://127.0.0.1:3021", "Cookie": e.cookie, "Content-Type": "application/json"}
	for k, v := range hdr {
		if v == "" {
			delete(h, k)
		} else {
			h[k] = v
		}
	}
	return do(e.h, method, path, body, h)
}

func (e *importEnv) fromPhone(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "phone.example"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", e.cookie)
	ctx := context.WithValue(req.Context(), tunnelKey{}, true)
	ctx = context.WithValue(ctx, phoneKey{}, phones.Identity{PhoneID: "p1", UserID: e.userID})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

func TestImportRoutesPreviewAndImport(t *testing.T) {
	e := newImportEnv(t)
	body, _ := json.Marshal(map[string]any{"path": e.source})
	rec := e.req("POST", "/api/import/preview", string(body), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview %d %s", rec.Code, rec.Body)
	}
	var rep struct {
		Applied    bool                  `json:"applied"`
		Source     struct{ Kind string } `json:"source"`
		Categories []struct {
			ID  string `json:"id"`
			New int    `json:"new"`
		} `json:"categories"`
	}
	json.Unmarshal(rec.Body.Bytes(), &rep)
	if rep.Applied || rep.Source.Kind != "codecli" || len(rep.Categories) != 9 {
		t.Fatalf("%s", rec.Body)
	}
	body, _ = json.Marshal(map[string]any{"path": e.source, "categories": []string{"titles", "archived"}})
	rec = e.req("POST", "/api/import", string(body), nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"applied":true`) {
		t.Fatalf("import %d %s", rec.Code, rec.Body)
	}
	rec = e.req("GET", "/api/import/sources", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"sources":`) {
		t.Fatalf("sources %d %s", rec.Code, rec.Body)
	}
}

func TestImportRoutesRefusals(t *testing.T) {
	e := newImportEnv(t)
	good, _ := json.Marshal(map[string]any{"path": e.source})
	own, _ := json.Marshal(map[string]any{"path": e.dataDir})
	nowhere, _ := json.Marshal(map[string]any{"path": filepath.Join(e.dataDir, "..", "nothing-here-at-all")})
	badCat, _ := json.Marshal(map[string]any{"path": e.source, "categories": []string{"users"}})
	cases := []struct {
		name, method, path, body string
		hdr                      map[string]string
		status                   int
		code                     string
	}{
		{"no session", "POST", "/api/import/preview", string(good), map[string]string{"Cookie": ""}, http.StatusUnauthorized, ""},
		{"not json", "POST", "/api/import/preview", string(good), map[string]string{"Content-Type": "text/plain"}, http.StatusUnsupportedMediaType, ""},
		{"other site", "POST", "/api/import", string(good), map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden, ""},
		{"unknown field", "POST", "/api/import/preview", `{"path":"x","password":"y"}`, nil, http.StatusBadRequest, ""},
		{"relative path", "POST", "/api/import/preview", `{"path":"auth.db"}`, nil, http.StatusBadRequest, "PATH_INVALID"},
		{"network share", "POST", "/api/import/preview", `{"path":"\\\\server\\share"}`, nil, http.StatusBadRequest, "PATH_INVALID"},
		{"own data", "POST", "/api/import/preview", string(own), nil, http.StatusBadRequest, "SOURCE_IS_GODCLI"},
		{"missing", "POST", "/api/import/preview", string(nowhere), nil, http.StatusNotFound, "SOURCE_NOT_FOUND"},
		{"bad category", "POST", "/api/import", string(badCat), nil, http.StatusBadRequest, "CATEGORY_INVALID"},
		{"no category", "POST", "/api/import", string(good), nil, http.StatusBadRequest, "CATEGORY_INVALID"},
	}
	for _, c := range cases {
		rec := e.req(c.method, c.path, c.body, c.hdr)
		if rec.Code != c.status {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
			continue
		}
		if c.code != "" && !strings.Contains(rec.Body.String(), `"code":"`+c.code+`"`) {
			t.Errorf("%s: %s", c.name, rec.Body)
		}
	}
}

func TestImportRoutesNotFromTunnel(t *testing.T) {
	e := newImportEnv(t)
	good, _ := json.Marshal(map[string]any{"path": e.source, "categories": []string{"titles"}})
	for _, r := range [][2]string{{"GET", "/api/import/sources"}, {"POST", "/api/import/preview"}, {"POST", "/api/import"}} {
		rec := e.fromPhone(r[0], r[1], string(good))
		if rec.Code != http.StatusNotFound || rec.Body.Len() != 0 {
			t.Errorf("%s %s from a phone: %d %q", r[0], r[1], rec.Code, rec.Body)
		}
		if !isUnder(cleanPath(r[1]), internalPaths) {
			t.Errorf("%s is not refused by the gate", r[1])
		}
	}
}
