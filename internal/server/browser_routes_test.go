package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/browser"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/mcpbrowser"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/store"
)

const browserTok = "browser-hook-token"

type browserEnv struct {
	h       http.Handler
	b       *browserRoutes
	cookie  string
	userID  int64
	dataDir string
	applied []bool
}

func newBrowserEnv(t *testing.T) *browserEnv {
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
	e := &browserEnv{cookie: SessionCookie + "=" + token, userID: user.ID, dataDir: dataDir}
	b := newBrowserRoutes(a, db, dataDir)
	t.Cleanup(b.mgr.CloseAll)
	b.hookToken = func() string { return browserTok }
	b.sessionOf = func(id string) (string, string, bool) { return "claude", "s1", id == "t1" }
	b.apply = func(on bool) { e.applied = append(e.applied, on) }
	b.find = func() (string, error) { return "", browser.ErrNoBrowser }
	b.register(mux)
	e.b = b
	e.h = secure(sameOrigin(mux))
	return e
}

func (e *browserEnv) req(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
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

func (e *browserEnv) fromPhone(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "phone.example"
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), tunnelKey{}, true)
	ctx = context.WithValue(ctx, phoneKey{}, phones.Identity{PhoneID: "p1", UserID: e.userID})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// tool calls the MCP bridge as "godcli mcp-browser" does.
func (e *browserEnv) tool(name, args string, hdr map[string]string) *httptest.ResponseRecorder {
	h := map[string]string{hookcli.TokenHeader: browserTok, "Content-Type": "application/json"}
	for k, v := range hdr {
		if v == "" {
			delete(h, k)
		} else {
			h[k] = v
		}
	}
	req := httptest.NewRequest("POST", mcpbrowser.Path+name, strings.NewReader(`{"terminalId":"t1","arguments":`+args+"}"))
	req.RemoteAddr = "127.0.0.1:50000"
	for k, v := range h {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func browserCode(rec *httptest.ResponseRecorder) string {
	var e struct{ Code string }
	json.Unmarshal(rec.Body.Bytes(), &e)
	return e.Code
}

func TestBrowserNeedsUser(t *testing.T) {
	e := newBrowserEnv(t)
	for _, p := range []string{"/api/browser/settings", "/api/browser/sessions", "/api/browser/profiles", "/api/browser/sessions/b000000000000/frame"} {
		if rec := e.req("GET", p, "", map[string]string{"Cookie": ""}); rec.Code != 401 {
			t.Fatalf("%s without session: %d", p, rec.Code)
		}
	}
	if rec := e.req("PUT", "/api/browser/settings", `{"enabled":true}`, map[string]string{"Origin": "https://evil.example"}); rec.Code != 403 {
		t.Fatalf("cross-site: %d", rec.Code)
	}
}

func TestBrowserSettings(t *testing.T) {
	e := newBrowserEnv(t)
	st := decode[browserStatus](t, e.req("GET", "/api/browser/settings", "", nil))
	if !st.Enabled || st.Visible || st.IdleMinutes != 30 || !st.Local || st.Browser != "" || st.InstallURL == "" || st.Max != browser.MaxSessions {
		t.Fatalf("defaults: %+v", st)
	}
	rec := e.req("PUT", "/api/browser/settings", `{"enabled":true,"visible":true,"idleMinutes":15}`, nil)
	if rec.Code != 200 {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if st = decode[browserStatus](t, rec); !st.Enabled || !st.Visible || st.IdleMinutes != 15 {
		t.Fatalf("saved: %+v", st)
	}
	if rec := e.req("PUT", "/api/browser/settings", `{"enabled":false}`, nil); rec.Code != 200 || e.b.settings().Enabled {
		t.Fatalf("turn off: %d %s", rec.Code, rec.Body)
	}
	if st = decode[browserStatus](t, e.req("PUT", "/api/browser/settings", `{"enabled":true}`, nil)); !slices.Equal(e.applied, []bool{false, true}) {
		t.Fatalf("MCP config not updated: %v", e.applied)
	}
	// Read back from the database.
	if again := newBrowserRoutes(e.b.auth, e.b.db, e.dataDir); again.settings() != st.browserSettings {
		t.Fatalf("not kept: %+v", again.settings())
	}
	again := newBrowserRoutes(e.b.auth, e.b.db, e.dataDir)
	again.mgr.CloseAll()
	for _, body := range []string{`{"idleMinutes":2}`, `{"idleMinutes":241}`, `{"other":1}`, `{"enabled":"yes"}`} {
		if rec := e.req("PUT", "/api/browser/settings", body, nil); rec.Code != 400 {
			t.Fatalf("%s: %d", body, rec.Code)
		}
	}
	if rec := e.req("PUT", "/api/browser/settings", `{"enabled":false}`, map[string]string{"Content-Type": "text/plain"}); rec.Code != 415 {
		t.Fatalf("text/plain: %d", rec.Code)
	}
	e.req("PUT", "/api/browser/settings", `{"enabled":false}`, nil)
	if len(e.applied) != 3 || e.applied[2] {
		t.Fatalf("MCP config not updated on turning off: %v", e.applied)
	}
}

func TestBrowserFromTheTunnel(t *testing.T) {
	e := newBrowserEnv(t)
	if rec := e.fromPhone("GET", "/api/browser/settings", ""); rec.Code != 200 || decode[browserStatus](t, rec).Local {
		t.Fatalf("phone settings: %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/api/browser/sessions", "/api/browser/profiles"} {
		if rec := e.fromPhone("GET", p, ""); rec.Code != 200 {
			t.Fatalf("phone %s: %d", p, rec.Code)
		}
	}
	// Watching and stopping work; a stop reaches the session lookup.
	if rec := e.fromPhone("DELETE", "/api/browser/sessions/b0123456789ab", ""); rec.Code != 404 || browserCode(rec) != "SESSION_NOT_FOUND" {
		t.Fatalf("phone stop: %d %s", rec.Code, rec.Body)
	}
	if rec := e.fromPhone("GET", "/api/browser/sessions/b0123456789ab/frame", ""); rec.Code != 404 || browserCode(rec) != "SESSION_NOT_FOUND" {
		t.Fatalf("phone frame: %d %s", rec.Code, rec.Body)
	}
	// Nothing else: no settings, no new session or profile, no input, no profile deleted.
	refused := [][3]string{
		{"PUT", "/api/browser/settings", `{"enabled":true}`},
		{"POST", "/api/browser/sessions", `{"profileName":"work"}`},
		{"POST", "/api/browser/sessions/b0123456789ab/input", `{"type":"text","text":"x"}`},
		{"POST", "/api/browser/sessions/b0123456789ab/navigate", `{"url":"https://example.com"}`},
		{"POST", "/api/browser/sessions/b0123456789ab/inspect", `{"x":1,"y":1}`},
		{"DELETE", "/api/browser/profiles/work", ""},
	}
	for _, r := range refused {
		if rec := e.fromPhone(r[0], r[1], r[2]); rec.Code != 404 || rec.Body.Len() != 0 {
			t.Fatalf("phone %s %s: %d %s", r[0], r[1], rec.Code, rec.Body)
		}
	}
	if !e.b.settings().Enabled {
		t.Fatal("a phone turned the browser off")
	}
}

func TestBrowserSessionAndProfileRoutes(t *testing.T) {
	e := newBrowserEnv(t)
	if rec := e.req("GET", "/api/browser/sessions", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sessions":[]`) {
		t.Fatalf("sessions: %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/api/browser/sessions/nope/frame", "/api/browser/sessions/b0123456789ab/frame"} {
		if rec := e.req("GET", p, "", nil); rec.Code != 404 || browserCode(rec) != "SESSION_NOT_FOUND" {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
	if rec := e.req("POST", "/api/browser/sessions", `{"url":"file:///C:/x"}`, nil); rec.Code != 400 || browserCode(rec) != "URL_NOT_ALLOWED" {
		t.Fatalf("file url: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("POST", "/api/browser/sessions", `{"profileName":"../x"}`, nil); rec.Code != 400 || browserCode(rec) != "PROFILE_INVALID" {
		t.Fatalf("bad profile: %d %s", rec.Code, rec.Body)
	}
	os.MkdirAll(filepath.Join(e.dataDir, "browser", "profiles", "work"), 0o700)
	if rec := e.req("GET", "/api/browser/profiles", "", nil); !strings.Contains(rec.Body.String(), `"name":"work"`) {
		t.Fatalf("profiles: %s", rec.Body)
	}
	for p, want := range map[string]string{"/api/browser/profiles/..%2Fwork": "PROFILE_INVALID", "/api/browser/profiles/con": "PROFILE_INVALID", "/api/browser/profiles/other": "PROFILE_NOT_FOUND"} {
		if rec := e.req("DELETE", p, "", nil); browserCode(rec) != want {
			t.Fatalf("%s: %d %s", p, rec.Code, rec.Body)
		}
	}
}

func TestBrowserMCPBridgeRefusals(t *testing.T) {
	e := newBrowserEnv(t)
	if rec := e.tool("browser_list_sessions", "{}", map[string]string{hookcli.TokenHeader: ""}); rec.Code != 403 {
		t.Fatalf("no token: %d", rec.Code)
	}
	if rec := e.tool("browser_list_sessions", "{}", map[string]string{hookcli.TokenHeader: "wrong"}); rec.Code != 403 {
		t.Fatalf("wrong token: %d", rec.Code)
	}
	req := httptest.NewRequest("POST", mcpbrowser.Path+"browser_list_sessions", strings.NewReader(`{"arguments":{}}`))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set(hookcli.TokenHeader, browserTok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req.WithContext(context.WithValue(req.Context(), tunnelKey{}, true)))
	if rec.Code != 403 {
		t.Fatalf("through the tunnel: %d", rec.Code)
	}
	e.req("PUT", "/api/browser/settings", `{"enabled":false}`, nil)
	if rec := e.tool("browser_list_sessions", "{}", nil); rec.Code != 403 || browserCode(rec) != "BROWSER_DISABLED" {
		t.Fatalf("turned off: %d %s", rec.Code, rec.Body)
	}
	e.req("PUT", "/api/browser/settings", `{"enabled":true}`, nil)
	if rec := e.tool("browser_nope", "{}", nil); rec.Code != 404 {
		t.Fatalf("unknown tool: %d", rec.Code)
	}
	if rec := e.tool("browser_list_sessions", "{}", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "sessions") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	secret := filepath.Join(e.dataDir, "godcli.db")
	secretJSON, _ := json.Marshal(secret)
	cases := map[string][3]string{
		"unknown argument": {"browser_snapshot", `{"sessionId":"b0123456789ab","x":1}`, "INVALID_ARGUMENTS"},
		"bad session id":   {"browser_snapshot", `{"sessionId":"../x"}`, "SESSION_NOT_FOUND"},
		"missing session":  {"browser_take_screenshot", `{"sessionId":"b0123456789ab"}`, "SESSION_NOT_FOUND"},
		"file URL":         {"browser_navigate", `{"sessionId":"b0123456789ab","url":"file:///C:/Windows/win.ini"}`, "URL_NOT_ALLOWED"},
		"javascript URL":   {"browser_tabs", `{"sessionId":"b0123456789ab","action":"new","url":"javascript:alert(1)"}`, "SESSION_NOT_FOUND"},
		"relative upload":  {"browser_upload_file", `{"sessionId":"b0123456789ab","paths":["a.txt"]}`, "UPLOAD_REFUSED"},
		"GodCLI's data":    {"browser_upload_file", `{"sessionId":"b0123456789ab","paths":[` + string(secretJSON) + `]}`, "UPLOAD_REFUSED"},
		"no text":          {"browser_type", `{"sessionId":"b0123456789ab"}`, "INVALID_ARGUMENTS"},
		"no fields":        {"browser_fill_form", `{"sessionId":"b0123456789ab","fields":[]}`, "INVALID_ARGUMENTS"},
		"field no target":  {"browser_fill_form", `{"sessionId":"b0123456789ab","fields":[{"value":"x"}]}`, "INVALID_ARGUMENTS"},
		"select no values": {"browser_select_option", `{"sessionId":"b0123456789ab","selector":"#a","values":[]}`, "INVALID_ARGUMENTS"},
		"long wait":        {"browser_wait_for", `{"sessionId":"b0123456789ab","timeoutMs":60000}`, "INVALID_ARGUMENTS"},
		"no script":        {"browser_evaluate", `{"sessionId":"b0123456789ab"}`, "INVALID_ARGUMENTS"},
		"script nowhere":   {"browser_evaluate", `{"sessionId":"b0123456789ab","script":"return 1"}`, "SESSION_NOT_FOUND"},
		"bad profile":      {"browser_create_session", `{"profileName":"a/b"}`, "PROFILE_INVALID"},
		"close unknown":    {"browser_close_session", `{"sessionId":"b0123456789ab"}`, "SESSION_NOT_FOUND"},
	}
	os.WriteFile(secret+"-x", []byte("x"), 0o600) // the database itself exists already
	for name, c := range cases {
		rec := e.tool(c[0], c[1], nil)
		if browserCode(rec) != c[2] {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

// TestBrowserLiveThroughTheBridge drives a real browser as an agent would. GODCLI_BROWSER_LIVE=1 turns it on.
func TestBrowserLiveThroughTheBridge(t *testing.T) {
	if os.Getenv("GODCLI_BROWSER_LIVE") != "1" {
		t.Skip("set GODCLI_BROWSER_LIVE=1 to drive a real browser")
	}
	if _, err := browser.Find(); err != nil {
		t.Skip(err)
	}
	home := t.TempDir()
	for _, d := range []string{"AppData/Local", "AppData/Roaming", "Desktop", "Documents", "Downloads"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	for k, v := range map[string]string{"USERPROFILE": home, "HOME": home, "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"), "APPDATA": filepath.Join(home, "AppData", "Roaming")} {
		t.Setenv(k, v)
	}
	e := newBrowserEnv(t)
	e.b.find = browser.Find
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<title>Live</title><button onclick="this.textContent='Done'">Press</button>`))
	}))
	defer page.Close()
	e.req("PUT", "/api/browser/settings", `{"enabled":true}`, nil)
	rec := e.tool("browser_create_session", "{}", nil)
	var created struct{ SessionID string }
	var reply mcpbrowser.Reply
	json.Unmarshal(rec.Body.Bytes(), &reply)
	json.Unmarshal([]byte(reply.Text), &created)
	if rec.Code != 200 || created.SessionID == "" {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	id := created.SessionID
	if rec := e.tool("browser_navigate", `{"sessionId":"`+id+`","url":"`+page.URL+`"}`, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Live") {
		t.Fatalf("navigate: %d %s", rec.Code, rec.Body)
	}
	rec = e.tool("browser_snapshot", `{"sessionId":"`+id+`"}`, nil)
	if !strings.Contains(rec.Body.String(), "button") {
		t.Fatalf("snapshot: %s", rec.Body)
	}
	if rec := e.tool("browser_click", `{"sessionId":"`+id+`","text":"Press"}`, nil); rec.Code != 200 {
		t.Fatalf("click: %d %s", rec.Code, rec.Body)
	}
	if rec := e.tool("browser_wait_for", `{"sessionId":"`+id+`","text":"Done"}`, nil); rec.Code != 200 {
		t.Fatalf("wait: %d %s", rec.Code, rec.Body)
	}
	for script, want := range map[string]string{
		"const r = await fetch('/x'); return { ok: r.ok, n: (await r.text()).length > 9 }": `"ok": true`,
		"document.title = 'x'":             "returned nothing",
		"return 'é'.repeat(150000)":        "cut: the result is 150002",
		"throw new Error('no such thing')": "no such thing",
		"return (":                         "SyntaxError",
		"location.href = '/other'; await new Promise(() => {})": "PAGE_CHANGED",
	} {
		args, _ := json.Marshal(map[string]string{"sessionId": id, "script": script})
		rec := e.tool("browser_evaluate", string(args), nil)
		var reply mcpbrowser.Reply
		json.Unmarshal(rec.Body.Bytes(), &reply)
		if !strings.Contains(reply.Text+rec.Body.String(), want) {
			t.Fatalf("evaluate %s: %d %.300s", script, rec.Code, rec.Body)
		}
	}
	rec = e.tool("browser_take_screenshot", `{"sessionId":"`+id+`"}`, nil)
	json.Unmarshal(rec.Body.Bytes(), &reply)
	if reply.Image == nil || len(reply.Image.Data) < 1000 || reply.Image.MimeType != "image/jpeg" {
		t.Fatalf("screenshot: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/browser/sessions", "", nil); !strings.Contains(rec.Body.String(), `"owner":"claude s1"`) {
		t.Fatalf("owner: %s", rec.Body)
	}
	if rec := e.req("GET", "/api/browser/sessions/"+id+"/frame", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"image"`) {
		t.Fatalf("frame: %d", rec.Code)
	}
	if rec := e.req("POST", "/api/browser/sessions/"+id+"/input", `{"type":"key","key":"Tab"}`, nil); rec.Code != 204 {
		t.Fatalf("input: %d %s", rec.Code, rec.Body)
	}
	rec = e.req("POST", "/api/browser/sessions/"+id+"/inspect", `{"x":14,"y":14}`, nil)
	var el browser.Element
	json.Unmarshal(rec.Body.Bytes(), &el)
	if rec.Code != 200 || el.Tag != "button" || el.Selector == "" || !strings.Contains(el.HTML, "Press") || el.Width == 0 || len(el.Styles) == 0 {
		t.Fatalf("inspect: %d %s", rec.Code, rec.Body)
	}
	t.Logf("inspect: %s", rec.Body)
	if rec := e.fromPhone("POST", "/api/browser/sessions/"+id+"/inspect", `{"x":1,"y":1}`); rec.Code == 200 {
		t.Fatal("inspect from the phone")
	}
	if rec := e.fromPhone("DELETE", "/api/browser/sessions/"+id, ""); rec.Code != 204 {
		t.Fatalf("phone stop: %d %s", rec.Code, rec.Body)
	}
	if len(e.b.mgr.List()) != 0 {
		t.Fatal("still running")
	}
}
