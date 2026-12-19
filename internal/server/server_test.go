package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func newHandler(t *testing.T) (http.Handler, *auth.Service) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := auth.New(db)
	web := fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/app.js": {Data: []byte("js")}}
	return New(Deps{Web: web, Auth: svc}), svc
}

func do(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:3021"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRegisterLoginAndCookie(t *testing.T) {
	h, _ := newHandler(t)
	same := map[string]string{"Origin": "http://127.0.0.1:3021", "Content-Type": "application/json"}
	rec := do(h, "POST", "/api/auth/register", `{"username":"owner","password":"a long password"}`, same)
	if rec.Code != http.StatusOK {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	cookie := rec.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie is not HttpOnly and SameSite=Strict: %+v", cookie)
	}
	if rec := do(h, "GET", "/api/auth/user", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("user without session: %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/auth/user", "", map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}); rec.Code != http.StatusOK {
		t.Fatalf("user with session: %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/auth/register", `{"username":"x","password":"a long password"}`, same); rec.Code != http.StatusConflict {
		t.Fatalf("second register: %d", rec.Code)
	}
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	h, _ := newHandler(t)
	rec := do(h, "POST", "/api/auth/login", `{"username":"a","password":"b"}`, map[string]string{"Origin": "https://evil.example"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site login: %d", rec.Code)
	}
	rec = do(h, "GET", "/api/terminal", "", map[string]string{"Origin": "https://evil.example", "Upgrade": "websocket"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site websocket: %d", rec.Code)
	}
}

func TestUnknownFieldsAndLargeBodiesAreRefused(t *testing.T) {
	h, _ := newHandler(t)
	same := map[string]string{"Origin": "http://127.0.0.1:3021", "Content-Type": "application/json"}
	if rec := do(h, "POST", "/api/auth/register", `{"username":"o","password":"a long password","admin":true}`, same); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	big := `{"username":"` + strings.Repeat("a", 10000) + `","password":"x"}`
	if rec := do(h, "POST", "/api/auth/register", big, same); rec.Code != http.StatusBadRequest {
		t.Fatalf("large body: %d", rec.Code)
	}
}

func TestLaunchOnlyFromThisComputer(t *testing.T) {
	h, svc := newHandler(t)
	svc.Register(t.Context(), "owner", "a long password")
	launch, _ := svc.NewLaunchToken()
	req := httptest.NewRequest("GET", "/api/auth/launch?t="+launch, nil)
	req.RemoteAddr = "192.168.1.50:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("launch from the network: %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/api/auth/launch?t="+launch, nil)
	req.RemoteAddr = "127.0.0.1:5000"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("launch from this computer: %d", rec.Code)
	}
}

func TestInterfaceRoutesAndHeaders(t *testing.T) {
	h, _ := newHandler(t)
	rec := do(h, "GET", "/session/abc", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "app") {
		t.Fatalf("client route: %d", rec.Code)
	}
	if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("security headers missing")
	}
	if rec := do(h, "GET", "/assets/app.js", "", nil); !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("assets are not cached")
	}
}

// A page of another site can post a form or text/plain without asking first:
// a JSON route accepts only application/json.
func TestJSONRoutesRefuseOtherContentTypes(t *testing.T) {
	h, _ := newHandler(t)
	body := `{"username":"owner","password":"a long password"}`
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", "application/jsonx"} {
		rec := do(h, "POST", "/api/auth/register", body, map[string]string{"Content-Type": ct})
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: %d", ct, rec.Code)
		}
	}
	if rec := do(h, "POST", "/api/auth/register", body, map[string]string{"Content-Type": "application/json; charset=utf-8"}); rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("application/json with charset: %d %s", rec.Code, rec.Body)
	}
}

func TestPolicyForbidsFormsAndBase(t *testing.T) {
	h, _ := newHandler(t)
	csp := do(h, "GET", "/", "", nil).Header().Get("Content-Security-Policy")
	for _, want := range []string{"form-action 'none'", "base-uri 'none'", "object-src 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %s", csp, want)
		}
	}
}
