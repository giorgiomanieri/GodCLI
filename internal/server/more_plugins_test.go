package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/plugins"
	"github.com/giorgiomanieri/godcli/internal/store"
)

type pluginsEnv struct {
	h      http.Handler
	cookie string
}

func newPluginsEnv(t *testing.T) *pluginsEnv {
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
	dir := filepath.Join(dataDir, "plugins", "hello")
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"name":"hello","version":"1.0.0","displayName":"Hello"}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "ui", "index.html"), []byte("<p>hi</p>"), 0o600)
	now := time.Now().UnixMilli()
	if _, err := db.Exec(`INSERT INTO more_plugins (name, source, enabled, build_approved, installed_at, updated_at) VALUES ('hello', 'https://example.com/h.git', 1, '', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	ps := plugins.New(db, dataDir)
	t.Cleanup(ps.StopAll)
	registerPluginsWith(mux, a, ps)
	return &pluginsEnv{h: secure(sameOrigin(mux)), cookie: SessionCookie + "=" + token}
}

func (e *pluginsEnv) req(method, path, body string, tunnel bool, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:3021"
	req.Header.Set("Origin", "http://127.0.0.1:3021")
	req.Header.Set("Cookie", e.cookie)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	if tunnel {
		req = req.WithContext(context.WithValue(req.Context(), tunnelKey{}, true))
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestPluginRoutesNeedUser(t *testing.T) {
	e := newPluginsEnv(t)
	for _, p := range []string{"/api/plugins", "/api/plugins/hello", "/api/plugins/hello/frame", "/api/plugins/hello/build", "/api/plugins/hello/rpc/x"} {
		if rec := e.req("GET", p, "", false, map[string]string{"Cookie": ""}); rec.Code != 401 {
			t.Errorf("%s without session: %d", p, rec.Code)
		}
	}
	if rec := e.req("POST", "/api/plugins", `{"url":"https://example.com/x.git"}`, false, map[string]string{"Origin": "https://evil.example"}); rec.Code != 403 {
		t.Errorf("cross-site install: %d", rec.Code)
	}
}

func TestPluginRoutesRefuseTunnel(t *testing.T) {
	e := newPluginsEnv(t)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/plugins", `{"url":"https://example.com/x.git"}`},
		{"GET", "/api/plugins/hello", ""},
		{"PATCH", "/api/plugins/hello", `{"enabled":false}`},
		{"DELETE", "/api/plugins/hello", ""},
		{"POST", "/api/plugins/hello/update", ""},
		{"GET", "/api/plugins/hello/build", ""},
		{"POST", "/api/plugins/hello/build", `{"confirm":true,"command":["x"]}`},
	} {
		if rec := e.req(c.method, c.path, c.body, true, nil); rec.Code != 404 {
			t.Errorf("%s %s through the tunnel: %d", c.method, c.path, rec.Code)
		}
	}
	// The list, the frame and rpc are not refused by the routes (the user check answers instead).
	for _, p := range []string{"/api/plugins", "/api/plugins/hello/frame", "/api/plugins/hello/rpc/x"} {
		if rec := e.req("GET", p, "", true, nil); rec.Code != 401 {
			t.Errorf("%s through the tunnel without a phone: %d", p, rec.Code)
		}
	}
}

func TestPluginRoutesFrameAndFiles(t *testing.T) {
	e := newPluginsEnv(t)
	rec := e.req("GET", "/api/plugins", "", false, nil)
	list := decode[struct{ Plugins []plugins.Plugin }](t, rec)
	if len(list.Plugins) != 1 || list.Plugins[0].Status != plugins.StatusReady {
		t.Fatalf("list: %s", rec.Body)
	}
	frame := decode[struct{ URL string }](t, e.req("GET", "/api/plugins/hello/frame", "", false, nil))
	if !strings.HasPrefix(frame.URL, "/api/plugins/hello/ui/") || !strings.HasSuffix(frame.URL, "/index.html") {
		t.Fatalf("frame: %q", frame.URL)
	}
	// The frame sends no cookie: the token is enough, and the page may be framed by GodCLI only.
	rec = e.req("GET", frame.URL, "", false, map[string]string{"Cookie": "", "Origin": ""})
	if rec.Code != 200 || rec.Body.String() != "<p>hi</p>" {
		t.Fatalf("entry: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" || rec.Header().Get("Content-Security-Policy") != plugins.FrameCSP {
		t.Fatalf("headers: %v", rec.Header())
	}
	base := strings.TrimSuffix(frame.URL, "index.html")
	for _, p := range []string{base + "%2e%2e/manifest.json", base + "..%2fmanifest.json", base + "../manifest.json", base + "%2e%2e%5cmanifest.json", strings.Replace(frame.URL, "/ui/", "/ui/x", 1)} {
		rec := e.req("GET", p, "", false, map[string]string{"Cookie": ""})
		if rec.Code == 200 || strings.Contains(rec.Body.String(), "displayName") {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body)
		}
	}
	if rec := e.req("GET", "/api/plugins/hello/rpc/x", "", false, nil); rec.Code != 502 {
		t.Errorf("rpc without a server: %d", rec.Code)
	}
	if rec := e.req("POST", "/api/plugins/hello/build", `{"confirm":false,"command":[]}`, false, nil); rec.Code != 400 {
		t.Errorf("unconfirmed build: %d", rec.Code)
	}
	if rec := e.req("POST", "/api/plugins/hello/build", `{"confirm":true,"command":["x"]}`, false, nil); rec.Code != 409 {
		t.Errorf("build of a plugin without one: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("PATCH", "/api/plugins/hello", `{"enabled":false}`, false, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"disabled"`) {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("GET", frame.URL, "", false, map[string]string{"Cookie": ""}); rec.Code != 404 {
		t.Errorf("file of a disabled plugin: %d", rec.Code)
	}
	if rec := e.req("POST", "/api/plugins", `{"url":"http://example.com/x.git"}`, false, nil); rec.Code != 400 {
		t.Errorf("http install: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("DELETE", "/api/plugins/nope", "", false, nil); rec.Code != 404 {
		t.Errorf("delete unknown: %d", rec.Code)
	}
}
