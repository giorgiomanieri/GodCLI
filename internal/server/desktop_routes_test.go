package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/desktop"
	"github.com/giorgiomanieri/godcli/internal/settings"
	"github.com/giorgiomanieri/godcli/internal/store"
)

type fakeDesktop struct {
	info      desktop.Info
	installed int
	revealed  []string
	relaunch  chan string
}

func (f *fakeDesktop) Info() desktop.Info { return f.info }
func (f *fakeDesktop) Install() (string, error) {
	if f.info.Installed {
		return "", desktop.ErrAlreadyInstalled
	}
	f.installed++
	return `C:\GodCLI\godcli.exe`, nil
}
func (f *fakeDesktop) Reveal(p string) error {
	if p == "" || p[0] != '/' && !strings.Contains(p, ":") {
		return desktop.ErrBadPath
	}
	if strings.Contains(p, "missing") {
		return desktop.ErrNotFound
	}
	f.revealed = append(f.revealed, p)
	return nil
}
func (f *fakeDesktop) Relaunch(exe string) { f.relaunch <- exe }

// signedIn returns a handler with settings and the fake desktop, and a session cookie.
func signedIn(t *testing.T, d Desktop) (http.Handler, *http.Cookie, *settings.Store) {
	t.Helper()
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
	st := settings.NewStore(db)
	h := New(Deps{Web: fstest.MapFS{"index.html": {Data: []byte("app")}}, Auth: svc, Settings: st, Desktop: d})
	return h, &http.Cookie{Name: SessionCookie, Value: tok}, st
}

func call(h http.Handler, c *http.Cookie, method, path, body, remote string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:3021"
	req.RemoteAddr = remote
	req.Header.Set("Origin", "http://127.0.0.1:3021")
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Content-Type", "application/json")
	}
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSettingsRoutes(t *testing.T) {
	h, c, _ := signedIn(t, nil)
	const local = "127.0.0.1:5000"
	if rec := call(h, nil, "GET", "/api/settings", "", local); rec.Code != 401 {
		t.Fatalf("without a session: %d", rec.Code)
	}
	rec := call(h, c, "GET", "/api/settings", "", local)
	var got settings.Settings
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got != settings.Default() {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = call(h, c, "PUT", "/api/settings", `{"appearance":{"theme":"dark","textSize":99},"bogus":1}`, local)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Appearance.Theme != "dark" || got.Appearance.TextSize != 14 || got.Appearance.Palette != "violet" {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "bogus") {
		t.Fatal("unknown key kept")
	}
	rec = call(h, c, "PUT", "/api/settings", `{"notifications":{"sound":false}}`, local)
	if json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Appearance.Theme != "dark" || got.Notifications.Sound {
		t.Fatalf("second put lost the first: %s", rec.Body)
	}
	for _, body := range []string{`[1,2]`, `"x"`, `null`, `{`, ``} {
		if rec := call(h, c, "PUT", "/api/settings", body, local); rec.Code != 400 || !strings.Contains(rec.Body.String(), "SETTINGS_INVALID") {
			t.Fatalf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestDesktopRoutes(t *testing.T) {
	const local, lan = "127.0.0.1:5000", "192.168.1.9:5000"
	// Without the desktop (--server mode): GET says so, changes are refused.
	h, c, _ := signedIn(t, nil)
	if rec := call(h, c, "GET", "/api/desktop", "", local); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"available":false`) {
		t.Fatalf("get without desktop: %d %s", rec.Code, rec.Body)
	}
	if rec := call(h, c, "POST", "/api/desktop/install", "", local); rec.Code != 404 || !strings.Contains(rec.Body.String(), "DESKTOP_UNAVAILABLE") {
		t.Fatalf("install without desktop: %d %s", rec.Code, rec.Body)
	}

	f := &fakeDesktop{info: desktop.Info{Available: true, Version: "1.0.0"}, relaunch: make(chan string, 1)}
	h, c, _ = signedIn(t, f)
	if rec := call(h, nil, "GET", "/api/desktop", "", local); rec.Code != 401 {
		t.Fatalf("get without a session: %d", rec.Code)
	}
	if rec := call(h, c, "GET", "/api/desktop", "", lan); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"available":true`) {
		t.Fatalf("get from the network: %d %s", rec.Code, rec.Body)
	}
	if rec := call(h, c, "POST", "/api/desktop/install", "", lan); rec.Code != 403 || f.installed != 0 {
		t.Fatalf("install from the network: %d", rec.Code)
	}
	if rec := call(h, c, "POST", "/api/desktop/install", "", local); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"restarting":true`) {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	if exe := <-f.relaunch; exe != `C:\GodCLI\godcli.exe` {
		t.Fatalf("relaunch %q", exe)
	}
	f.info.Installed = true
	if rec := call(h, c, "POST", "/api/desktop/install", "", local); rec.Code != 409 || !strings.Contains(rec.Body.String(), "ALREADY_INSTALLED") {
		t.Fatalf("second install: %d %s", rec.Code, rec.Body)
	}
	if rec := call(h, c, "POST", "/api/desktop/reveal", `{"path":"C:\\Users\\x\\file.txt"}`, local); rec.Code != 200 || len(f.revealed) != 1 {
		t.Fatalf("reveal: %d %s", rec.Code, rec.Body)
	}
	if rec := call(h, c, "POST", "/api/desktop/reveal", `{"path":"C:\\missing"}`, local); rec.Code != 404 {
		t.Fatalf("reveal missing: %d", rec.Code)
	}
	if rec := call(h, c, "POST", "/api/desktop/reveal", `{"path":"relative"}`, local); rec.Code != 400 {
		t.Fatalf("reveal relative: %d", rec.Code)
	}
	if rec := call(h, c, "POST", "/api/desktop/reveal", `{"path":"C:\\x","run":true}`, local); rec.Code != 400 {
		t.Fatalf("reveal with unknown field: %d", rec.Code)
	}
	if rec := call(h, c, "POST", "/api/desktop/reveal", `{"path":"C:\\x"}`, lan); rec.Code != 403 {
		t.Fatalf("reveal from the network: %d", rec.Code)
	}
}
