package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/taskmaster"
	"github.com/giorgiomanieri/godcli/internal/workspace"
)

type tmFixture struct {
	h, tunnel http.Handler
	cookie    *http.Cookie
	root      string
}

func newTaskmasterFixture(t *testing.T) *tmFixture {
	t.Helper()
	// No task-master on the PATH: the routes never find the user's own.
	t.Setenv("PATH", t.TempDir())
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := auth.New(db)
	u, err := svc.Register(context.Background(), "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := svc.OpenSession(context.Background(), u.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".taskmaster", "tasks"), 0o755)
	os.WriteFile(filepath.Join(root, ".taskmaster", "tasks", "tasks.json"), []byte(`{"master":{"tasks":[{"id":1,"title":"A","status":"pending","dependencies":[],"subtasks":[]}]}}`), 0o644)
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	ws := workspace.New(func(context.Context) ([]string, error) { return []string{root}, nil })
	(&taskmasterRoutes{auth: a, ws: ws, svc: taskmaster.New(context.Background(), t.TempDir())}).register(mux)
	h := secure(sameOrigin(mux))
	tunnel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), tunnelKey{}, true)
		ctx = context.WithValue(ctx, phoneKey{}, phones.Identity{PhoneID: "p1", UserID: u.ID})
		h.ServeHTTP(w, r.WithContext(ctx))
	})
	return &tmFixture{h: h, tunnel: tunnel, cookie: &http.Cookie{Name: SessionCookie, Value: tok}, root: root}
}

func (f *tmFixture) do(h http.Handler, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	req.AddCookie(f.cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (f *tmFixture) body(extra string) string {
	r, _ := json.Marshal(f.root)
	if extra == "" {
		return `{"root":` + string(r) + `}`
	}
	return `{"root":` + string(r) + "," + extra + "}"
}

func tmCode(rec *httptest.ResponseRecorder) string {
	var b struct {
		Code string `json:"code"`
	}
	json.Unmarshal(rec.Body.Bytes(), &b)
	return b.Code
}

func TestTaskmasterRoutes(t *testing.T) {
	f := newTaskmasterFixture(t)
	q := "?root=" + url.QueryEscape(f.root)

	// Signed in only.
	req := httptest.NewRequest("GET", "/api/taskmaster/tasks"+q, nil)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}

	// Only the user's projects.
	other := t.TempDir()
	if rec := f.do(f.h, "GET", "/api/taskmaster/tasks?root="+url.QueryEscape(other), ""); rec.Code != http.StatusForbidden || tmCode(rec) != "ROOT_NOT_ALLOWED" {
		t.Fatalf("other folder: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.h, "GET", "/api/taskmaster/tasks?root=relative", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("relative root: %d", rec.Code)
	}

	rec = f.do(f.h, "GET", "/api/taskmaster/tasks"+q, "")
	var b taskmaster.Board
	json.Unmarshal(rec.Body.Bytes(), &b)
	if rec.Code != 200 || !b.Exists || len(b.Tasks) != 1 || b.Next != "1" {
		t.Fatalf("board: %d %s", rec.Code, rec.Body)
	}
	// Unchanged since the version the interface has.
	if rec := f.do(f.h, "GET", "/api/taskmaster/tasks"+q+"&since="+b.Version, ""); !strings.Contains(rec.Body.String(), `"unchanged":true`) {
		t.Fatalf("since: %s", rec.Body)
	}

	// Status change.
	rec = f.do(f.h, "PATCH", "/api/taskmaster/tasks/1", f.body(`"status":"in-progress"`))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"in-progress"`) {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.h, "GET", "/api/taskmaster/tasks"+q+"&since="+b.Version, ""); strings.Contains(rec.Body.String(), "unchanged") {
		t.Fatal("the version did not follow the change")
	}

	// Bodies: JSON only, no unknown fields, valid values.
	req = httptest.NewRequest("PATCH", "/api/taskmaster/tasks/1", strings.NewReader(f.body(`"status":"done"`)))
	req.Header.Set("Content-Type", "text/plain")
	req.AddCookie(f.cookie)
	rec = httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain: %d", rec.Code)
	}
	if rec := f.do(f.h, "PATCH", "/api/taskmaster/tasks/1", f.body(`"status":"done","owner":"x"`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	if rec := f.do(f.h, "PATCH", "/api/taskmaster/tasks/1", f.body(`"status":"wip"`)); tmCode(rec) != "STATUS_INVALID" {
		t.Fatalf("bad status: %s", rec.Body)
	}
	if rec := f.do(f.h, "PATCH", "/api/taskmaster/tasks/9", f.body(`"status":"done"`)); rec.Code != http.StatusNotFound {
		t.Fatalf("missing task: %d", rec.Code)
	}
	// A page of another site cannot change tasks.
	if rec := f.do(f.h, "PATCH", "/api/taskmaster/tasks/1", f.body(`"status":"done"`), "Origin", "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site: %d", rec.Code)
	}

	// Create, from the computer.
	rec = f.do(f.h, "POST", "/api/taskmaster/tasks", f.body(`"title":"B","priority":"high","dependencies":["1"]`))
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"created":"2"`) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}

	// Status of the project; init without the CLI installed.
	rec = f.do(f.h, "GET", "/api/taskmaster/status"+q, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"installed":false`) || !strings.Contains(rec.Body.String(), `"local":true`) {
		t.Fatalf("status: %s", rec.Body)
	}
	if rec := f.do(f.h, "POST", "/api/taskmaster/init", f.body("")); tmCode(rec) != "ALREADY_INITIALIZED" {
		t.Fatalf("init: %s", rec.Body)
	}
	if rec := f.do(f.h, "POST", "/api/taskmaster/parse-prd", f.body(`"name":"../../secret.txt"`)); tmCode(rec) != "PRD_NAME_INVALID" {
		t.Fatalf("parse traversal: %s", rec.Body)
	}
	if rec := f.do(f.h, "PUT", "/api/taskmaster/prd", f.body(`"name":"prd.md","content":"# PRD"`)); rec.Code != 200 {
		t.Fatalf("write prd: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.h, "GET", "/api/taskmaster/prd"+q+"&name=prd.md", ""); !strings.Contains(rec.Body.String(), "# PRD") {
		t.Fatalf("read prd: %s", rec.Body)
	}
	if rec := f.do(f.h, "POST", "/api/taskmaster/parse-prd", f.body(`"name":"prd.md"`)); tmCode(rec) != "TASKS_EXIST" {
		t.Fatalf("parse with tasks: %s", rec.Body)
	}
	if rec := f.do(f.h, "POST", "/api/taskmaster/parse-prd", f.body(`"name":"prd.md","mode":"append"`)); tmCode(rec) != "NOT_INSTALLED" {
		t.Fatalf("parse without cli: %s", rec.Body)
	}
	if rec := f.do(f.h, "GET", "/api/taskmaster/job"+q, ""); rec.Body.String() != "{\"job\":null}\n" {
		t.Fatalf("job: %s", rec.Body)
	}
}

func TestTaskmasterFromThePhone(t *testing.T) {
	f := newTaskmasterFixture(t)
	q := "?root=" + url.QueryEscape(f.root)
	if rec := f.do(f.tunnel, "GET", "/api/taskmaster/tasks"+q, ""); rec.Code != 200 {
		t.Fatalf("read: %d", rec.Code)
	}
	if rec := f.do(f.tunnel, "GET", "/api/taskmaster/status"+q, ""); !strings.Contains(rec.Body.String(), `"local":false`) {
		t.Fatalf("status: %s", rec.Body)
	}
	if rec := f.do(f.tunnel, "PATCH", "/api/taskmaster/tasks/1", f.body(`"status":"done"`)); rec.Code != 200 {
		t.Fatalf("status change: %d %s", rec.Code, rec.Body)
	}
	refused := []struct{ method, path, body string }{
		{"PATCH", "/api/taskmaster/tasks/1", f.body(`"title":"x"`)},
		{"PATCH", "/api/taskmaster/tasks/1", f.body(`"status":"done","details":"x"`)},
		{"POST", "/api/taskmaster/tasks", f.body(`"title":"x"`)},
		{"POST", "/api/taskmaster/init", f.body("")},
		{"POST", "/api/taskmaster/parse-prd", f.body(`"name":"prd.md","mode":"append"`)},
		{"PUT", "/api/taskmaster/prd", f.body(`"name":"prd.md","content":"x"`)},
		{"GET", "/api/taskmaster/prd" + q + "&name=prd.md", ""},
	}
	for _, c := range refused {
		if rec := f.do(f.tunnel, c.method, c.path, c.body); rec.Code != http.StatusForbidden || tmCode(rec) != "LOCAL_ONLY" {
			t.Errorf("%s %s %s: %d %s", c.method, c.path, c.body, rec.Code, rec.Body)
		}
	}
	// The gate does not even let them through.
	for _, p := range []string{"/api/taskmaster/init", "/API/TaskMaster/Parse-PRD", "/api/taskmaster/prd", "/api/taskmaster//prd/"} {
		if !isUnder(cleanPath(p), internalPaths) {
			t.Errorf("%s passes the gate", p)
		}
	}
	for _, p := range []string{"/api/taskmaster/tasks", "/api/taskmaster/status", "/api/taskmaster/job"} {
		if isUnder(cleanPath(p), internalPaths) {
			t.Errorf("%s is blocked at the gate", p)
		}
	}
}
