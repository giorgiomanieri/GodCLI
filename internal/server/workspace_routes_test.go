package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/workspace"
)

type wsFixture struct {
	h      http.Handler
	tunnel http.Handler
	cookie *http.Cookie
	root   string
	ws     *workspace.Service
}

func newWorkspaceFixture(t *testing.T) *wsFixture {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = Test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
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
	ws := workspace.New(func(context.Context) ([]string, error) { return []string{root}, nil })
	ws.Trash = func(p string) error { return os.RemoveAll(p) }
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	(&workspaceRoutes{auth: a, ws: ws}).register(mux)
	h := secure(sameOrigin(mux))
	// What the gate does for a paired phone.
	tunnel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), tunnelKey{}, true)
		ctx = context.WithValue(ctx, phoneKey{}, phones.Identity{PhoneID: "p1", UserID: u.ID})
		h.ServeHTTP(w, r.WithContext(ctx))
	})
	return &wsFixture{h: h, tunnel: tunnel, cookie: &http.Cookie{Name: SessionCookie, Value: tok}, root: root, ws: ws}
}

func (f *wsFixture) q(path string, kv ...string) string {
	v := url.Values{"root": {f.root}}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return path + "?" + v.Encode()
}

func (f *wsFixture) body(extra map[string]any) string {
	m := map[string]any{"root": f.root}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func code(rec *httptest.ResponseRecorder) string {
	var e struct{ Code string }
	json.Unmarshal(rec.Body.Bytes(), &e)
	return e.Code
}

func TestWorkspaceRoutesFiles(t *testing.T) {
	f := newWorkspaceFixture(t)
	const local = "127.0.0.1:5000"
	os.WriteFile(filepath.Join(f.root, "a.txt"), []byte("hello\n"), 0o644)

	if rec := call(f.h, nil, "GET", f.q("/api/workspace/tree"), "", local); rec.Code != 401 {
		t.Fatalf("no session: %d", rec.Code)
	}
	rec := call(f.h, f.cookie, "GET", f.q("/api/workspace/tree"), "", local)
	var l workspace.Listing
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &l) != nil || len(l.Entries) != 1 || l.Entries[0].Name != "a.txt" {
		t.Fatalf("tree: %d %s", rec.Code, rec.Body)
	}
	other := t.TempDir()
	if rec := call(f.h, f.cookie, "GET", "/api/workspace/tree?root="+url.QueryEscape(other), "", local); rec.Code != 403 || code(rec) != "ROOT_NOT_ALLOWED" {
		t.Fatalf("unknown root: %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"../", "..\\..", "C:/Windows", "\\\\server\\share", "a.txt:secret"} {
		if rec := call(f.h, f.cookie, "GET", f.q("/api/workspace/file", "path", p), "", local); rec.Code != 400 || code(rec) != "PATH_INVALID" {
			t.Fatalf("path %q: %d %s", p, rec.Code, rec.Body)
		}
	}

	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/file", "path", "a.txt"), "", local)
	var file workspace.File
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &file) != nil || file.Content != "hello\n" || file.Hash == "" {
		t.Fatalf("read: %d %s", rec.Code, rec.Body)
	}
	rec = call(f.h, f.cookie, "PUT", "/api/workspace/file", f.body(map[string]any{"path": "a.txt", "content": "changed\n", "baseHash": file.Hash, "eol": "lf"}), local)
	if rec.Code != 200 {
		t.Fatalf("write: %d %s", rec.Code, rec.Body)
	}
	rec = call(f.h, f.cookie, "PUT", "/api/workspace/file", f.body(map[string]any{"path": "a.txt", "content": "stale\n", "baseHash": file.Hash}), local)
	if rec.Code != 409 || code(rec) != "FILE_CHANGED" {
		t.Fatalf("conflict: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "PUT", "/api/workspace/file", f.body(map[string]any{"path": "a.txt", "bogus": 1}), local); rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}

	if rec := call(f.h, f.cookie, "POST", "/api/workspace/create", f.body(map[string]any{"path": "dir", "kind": "dir"}), local); rec.Code != 200 {
		t.Fatalf("mkdir: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/create", f.body(map[string]any{"path": "dir", "kind": "dir"}), local); code(rec) != "PATH_EXISTS" {
		t.Fatalf("mkdir again: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/create", f.body(map[string]any{"path": "x", "kind": "pipe"}), local); code(rec) != "KIND_INVALID" {
		t.Fatalf("kind: %s", rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/rename", f.body(map[string]any{"from": "a.txt", "to": "dir/b.txt"}), local); rec.Code != 200 {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/create", f.body(map[string]any{"path": "dir/CON", "kind": "file"}), local); code(rec) != "PATH_INVALID" {
		t.Fatalf("device: %s", rec.Body)
	}

	// Upload with progress is a plain multipart POST.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "pic.svg")
	fw.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	mw.Close()
	req := httptest.NewRequest("POST", f.q("/api/workspace/upload", "path", "dir"), &buf)
	req.Host, req.RemoteAddr = "127.0.0.1:3021", local
	req.Header.Set("Origin", "http://127.0.0.1:3021")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(f.cookie)
	up := httptest.NewRecorder()
	f.h.ServeHTTP(up, req)
	if up.Code != 200 || !strings.Contains(up.Body.String(), `"path":"dir/pic.svg"`) {
		t.Fatalf("upload: %d %s", up.Code, up.Body)
	}
	if rec := call(f.h, f.cookie, "POST", f.q("/api/workspace/upload"), "not multipart", local); rec.Code != 400 {
		t.Fatalf("bad upload: %d", rec.Code)
	}

	// Pictures inline but sandboxed, anything else a download.
	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/raw", "path", "dir/pic.svg"), "", local)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline") {
		t.Fatalf("raw svg: %d %v", rec.Code, rec.Header())
	}
	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/raw", "path", "dir/b.txt"), "", local)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("raw text: %d %v", rec.Code, rec.Header())
	}

	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/files"), "", local)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "dir/b.txt") {
		t.Fatalf("files: %d %s", rec.Code, rec.Body)
	}
	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/search", "q", "changed"), "", local)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"line":1`) {
		t.Fatalf("search: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "GET", f.q("/api/workspace/search", "q", "(", "regex", "1"), "", local); code(rec) != "QUERY_INVALID" {
		t.Fatalf("bad regex: %s", rec.Body)
	}

	// Through the tunnel: reading and editing work, deleting does not.
	if rec := call(f.tunnel, nil, "GET", f.q("/api/workspace/file", "path", "dir/b.txt"), "", local); rec.Code != 200 {
		t.Fatalf("phone read: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.tunnel, nil, "POST", "/api/workspace/delete", f.body(map[string]any{"path": "dir/b.txt"}), local); rec.Code != 403 || code(rec) != "LOCAL_ONLY" {
		t.Fatalf("phone delete: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/delete", f.body(map[string]any{"path": "dir/b.txt"}), local); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"trashed":true`) {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/delete", f.body(map[string]any{"path": ""}), local); code(rec) != "PATH_INVALID" {
		t.Fatalf("delete root: %s", rec.Body)
	}
	f.ws.Trash = nil
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/delete", f.body(map[string]any{"path": "dir"}), local); code(rec) != "TRASH_UNAVAILABLE" {
		t.Fatalf("no trash: %s", rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/delete", f.body(map[string]any{"path": "dir", "permanent": true}), local); rec.Code != 200 {
		t.Fatalf("permanent: %d %s", rec.Code, rec.Body)
	}

	// Another site's page cannot change files.
	req = httptest.NewRequest("POST", "/api/workspace/create", strings.NewReader(f.body(map[string]any{"path": "evil", "kind": "file"})))
	req.Host, req.RemoteAddr = "127.0.0.1:3021", local
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(f.cookie)
	cross := httptest.NewRecorder()
	f.h.ServeHTTP(cross, req)
	if cross.Code != 403 {
		t.Fatalf("cross-site: %d", cross.Code)
	}
}

func TestWorkspaceRoutesGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	f := newWorkspaceFixture(t)
	const local = "127.0.0.1:5000"
	rec := call(f.h, f.cookie, "GET", f.q("/api/workspace/git/status"), "", local)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"repo":false`) {
		t.Fatalf("no repo: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "GET", f.q("/api/workspace/git/log"), "", local); code(rec) != "NOT_A_REPO" {
		t.Fatalf("log: %s", rec.Body)
	}
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = f.root
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(f.root, "a.txt"), []byte("one\n"), 0o644)
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/stage", f.body(map[string]any{"all": true}), local); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"staged":true`) {
		t.Fatalf("stage: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/stage", f.body(map[string]any{"paths": []string{"../x"}}), local); code(rec) != "PATH_INVALID" {
		t.Fatalf("stage out: %s", rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/commit", f.body(map[string]any{"message": ""}), local); code(rec) != "MESSAGE_INVALID" {
		t.Fatalf("empty commit: %s", rec.Body)
	}
	// Committing works from the phone too.
	rec = call(f.tunnel, nil, "POST", "/api/workspace/git/commit", f.body(map[string]any{"message": "first"}), local)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"commit":"`) {
		t.Fatalf("commit: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/commit", f.body(map[string]any{"message": "nothing"}), local); rec.Code != 409 || code(rec) != "GIT_FAILED" {
		t.Fatalf("nothing to commit: %d %s", rec.Code, rec.Body)
	}
	os.WriteFile(filepath.Join(f.root, "a.txt"), []byte("two\n"), 0o644)
	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/git/diff", "path", "a.txt"), "", local)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "+two") {
		t.Fatalf("diff: %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/api/workspace/git/discard", "/api/workspace/git/push", "/api/workspace/git/branches/delete"} {
		if rec := call(f.tunnel, nil, "POST", p, f.body(map[string]any{"paths": []string{"a.txt"}}), local); rec.Code != 403 || code(rec) != "LOCAL_ONLY" {
			t.Fatalf("phone %s: %d %s", p, rec.Code, rec.Body)
		}
	}
	if rec := call(f.tunnel, nil, "POST", "/api/workspace/git/push", f.body(nil), local); code(rec) != "LOCAL_ONLY" {
		t.Fatalf("phone push: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/push", f.body(nil), local); code(rec) != "NO_REMOTE" {
		t.Fatalf("push: %s", rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/discard", f.body(map[string]any{"paths": []string{"a.txt"}}), local); rec.Code != 200 {
		t.Fatalf("discard: %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "a.txt")); string(b) != "one\n" {
		t.Fatalf("discarded: %q", b)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/branches", f.body(map[string]any{"name": "--force"}), local); code(rec) != "REF_INVALID" {
		t.Fatalf("bad branch: %s", rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/branches", f.body(map[string]any{"name": "dev"}), local); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"branch":"dev"`) {
		t.Fatalf("create branch: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/checkout", f.body(map[string]any{"name": "main"}), local); rec.Code != 200 {
		t.Fatalf("checkout: %d %s", rec.Code, rec.Body)
	}
	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/git/branches"), "", local)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"dev"`) {
		t.Fatalf("branches: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "POST", "/api/workspace/git/branches/delete", f.body(map[string]any{"name": "dev"}), local); rec.Code != 200 {
		t.Fatalf("delete merged branch: %d %s", rec.Code, rec.Body)
	}
	rec = call(f.h, f.cookie, "GET", f.q("/api/workspace/git/log", "limit", "10"), "", local)
	var h workspace.History
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &h) != nil || len(h.Commits) != 1 {
		t.Fatalf("log: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "GET", f.q("/api/workspace/git/commit", "hash", h.Commits[0].Hash), "", local); rec.Code != 200 || !strings.Contains(rec.Body.String(), "+one") {
		t.Fatalf("show: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.h, f.cookie, "GET", f.q("/api/workspace/git/commit", "hash", "--all"), "", local); code(rec) != "REF_INVALID" {
		t.Fatalf("show bad: %s", rec.Body)
	}
}

// The block is wired from Deps: without the project among the catalog's, nothing is reachable.
func TestRegisterWorkspaceUsesCatalog(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := auth.New(db)
	u, _ := svc.Register(context.Background(), "owner", "a long password")
	tok, _ := svc.OpenSession(context.Background(), u.ID, "test")
	empty := t.TempDir()
	h := New(Deps{Web: fstest.MapFS{"index.html": {Data: []byte("app")}}, Auth: svc, Catalog: catalog.New(db, catalog.Roots{ClaudeProjects: empty, CodexSessions: empty})})
	rec := call(h, &http.Cookie{Name: SessionCookie, Value: tok}, "GET", "/api/workspace/tree?root="+url.QueryEscape(t.TempDir()), "", "127.0.0.1:1")
	if rec.Code != 403 || code(rec) != "ROOT_NOT_ALLOWED" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// From a phone nothing overwrites a file changed on disk or replaces one, and
// nobody writes into .git.
func TestWorkspaceRoutesTunnelOverwriteAndGitDir(t *testing.T) {
	f := newWorkspaceFixture(t)
	const local = "127.0.0.1:5000"
	os.WriteFile(filepath.Join(f.root, "a.txt"), []byte("disk\n"), 0o644)
	os.MkdirAll(filepath.Join(f.root, ".git"), 0o755)
	rec := call(f.tunnel, nil, "PUT", "/api/workspace/file", f.body(map[string]any{"path": "a.txt", "content": "phone", "force": true}), local)
	if rec.Code != 403 || code(rec) != "LOCAL_ONLY" {
		t.Fatalf("force from the tunnel: %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "a.txt")); string(b) != "disk\n" {
		t.Fatalf("file overwritten: %q", b)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "a.txt")
	fw.Write([]byte("phone"))
	mw.Close()
	req := httptest.NewRequest("POST", f.q("/api/workspace/upload", "path", "", "overwrite", "1"), &buf)
	req.Host, req.RemoteAddr = "127.0.0.1:3021", local
	req.Header.Set("Origin", "http://127.0.0.1:3021")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	up := httptest.NewRecorder()
	f.tunnel.ServeHTTP(up, req)
	if up.Code != 403 || code(up) != "LOCAL_ONLY" {
		t.Fatalf("overwrite from the tunnel: %d %s", up.Code, up.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "a.txt")); string(b) != "disk\n" {
		t.Fatalf("file replaced: %q", b)
	}
	// On the computer forcing still works.
	if rec := call(f.h, f.cookie, "PUT", "/api/workspace/file", f.body(map[string]any{"path": "a.txt", "content": "pc", "force": true}), local); rec.Code != 200 {
		t.Fatalf("force on the computer: %d %s", rec.Code, rec.Body)
	}
	rec = call(f.h, f.cookie, "POST", "/api/workspace/create", f.body(map[string]any{"path": ".git/hooks", "kind": "dir"}), local)
	if rec.Code != 403 || code(rec) != "GIT_DIR" {
		t.Fatalf("create in .git: %d %s", rec.Code, rec.Body)
	}
}
