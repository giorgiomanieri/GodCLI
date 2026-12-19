package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/desktop"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/remote"
	"github.com/giorgiomanieri/godcli/internal/settings"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestTunnelGate(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	authSvc := auth.New(db)
	user, err := authSvc.Register(context.Background(), "tester", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	ph := phones.New(db, func() string { return "godcli.example.com" })
	vapid, err := phones.LoadVAPID(filepath.Join(dir, "vapid.pem"))
	if err != nil {
		t.Fatal(err)
	}
	main := New(Deps{Web: fstest.MapFS{"index.html": {Data: []byte("app")}}, Auth: authSvc,
		Remote:   &Remote{Tunnel: remote.NewTunnel(dir), Phones: ph, Notifier: phones.NewNotifier(ph, vapid), VAPID: vapid},
		Settings: settings.NewStore(db), Desktop: &fakeDesktop{info: desktop.Info{Available: true}, relaunch: make(chan string, 1)}})
	gate := Gate(ph, main)

	do := func(h http.Handler, method, path, body, key string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, r)
		req.Host = "godcli.example.com"
		req.RemoteAddr = "127.0.0.1:5555" // cloudflared runs on this computer
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if key != "" {
			req.AddCookie(&http.Cookie{Name: PhoneCookie, Value: key})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Without a key nothing is there, the page included.
	for _, p := range []string{"/", "/api/auth/status", "/api/phones/self", "/index.html"} {
		if rec := do(gate, "GET", p, "", ""); rec.Code != 404 || rec.Body.Len() != 0 {
			t.Fatalf("%s without a key: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	// The claim exists only through the tunnel.
	if rec := do(main, "POST", "/api/phones/claim", `{"code":"x","name":"p"}`, ""); rec.Code != 404 {
		t.Fatalf("claim outside the tunnel: %d", rec.Code)
	}
	if rec := do(gate, "POST", "/api/phones/claim", `{"code":"wrong-code-wrong-code1","name":"p"}`, ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), "PHONE_CODE_INVALID") {
		t.Fatalf("wrong code: %d %s", rec.Code, rec.Body.String())
	}
	uri, _, err := ph.CreatePairing(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(uri, "godcli://pair?host=godcli.example.com&code=") {
		t.Fatalf("uri %s", uri)
	}
	code := uri[strings.Index(uri, "code=")+5:]
	rec := do(gate, "POST", "/api/phones/claim", `{"code":"`+code+`","name":"Pixel"}`, "")
	var claimed struct {
		Data struct{ Key, PhoneID string } `json:"data"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &claimed) != nil || claimed.Data.Key == "" {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	key := claimed.Data.Key
	// The code works once.
	if rec := do(gate, "POST", "/api/phones/claim", `{"code":"`+code+`","name":"Pixel"}`, ""); rec.Code != 403 {
		t.Fatalf("second claim: %d", rec.Code)
	}

	// With the key the phone is signed in, page and API.
	if rec := do(gate, "GET", "/api/auth/status", "", key); !strings.Contains(rec.Body.String(), `"signedIn":true`) {
		t.Fatalf("status with key: %s", rec.Body.String())
	}
	if rec := do(gate, "GET", "/", "", key); rec.Code != 200 || rec.Body.String() != "app" {
		t.Fatalf("page with key: %d", rec.Code)
	}
	if rec := do(gate, "GET", "/api/phones/self", "", key); rec.Code != 200 || !strings.Contains(rec.Body.String(), vapid.PublicKey()) {
		t.Fatalf("self: %d %s", rec.Code, rec.Body.String())
	}
	// A phone cannot change the settings, open links on the PC or reach the hooks.
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/phones/pairing", ""},
		{"POST", "/api/remote/tunnel/disable", ""},
		{"DELETE", "/api/remote/tunnel", ""},
		{"POST", "/API/Phones/Pairing", ""},
		{"POST", "/api/phones/./pairing", ""},
		{"POST", "/api//remote/tunnel/disable", ""},
		{"POST", "/api/phones%2Fpairing", ""},
		{"POST", "/api/open", `{"url":"https://example.com"}`},
		{"POST", "/api/hooks/Stop", "{}"},
		{"GET", "/api/auth/launch?t=x", ""},
		{"DELETE", "/api/sessions/claude/11111111-1111-1111-1111-111111111111", ""},
		{"DELETE", "/API/Sessions/codex/x", ""},
		{"GET", "/api/desktop", ""},
		{"GET", "/API/Desktop/", ""},
		{"POST", "/api/desktop/install", ""},
		{"POST", "/api/desktop/reveal", `{"path":"C:\\Windows"}`},
		{"POST", "/api/%64esktop/install", ""},
	} {
		if rec := do(gate, c.method, c.path, c.body, key); rec.Code != 404 {
			t.Fatalf("%s %s from the phone: %d", c.method, c.path, rec.Code)
		}
	}
	// Renaming, pinning and archiving a session work from the phone (only deleting does not).
	if rec := do(gate, "PATCH", "/api/sessions/claude/x", `{"pinned":true}`, key); rec.Code == 404 {
		t.Fatalf("patch of a session from the phone: %d", rec.Code)
	}
	// The user's settings work from the phone, but not how GodCLI starts on the computer.
	if rec := do(gate, "PUT", "/api/settings", `{"appearance":{"theme":"light"},"desktop":{"startWithWindows":true}}`, key); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"theme":"light"`) || !strings.Contains(rec.Body.String(), `"startWithWindows":false`) {
		t.Fatalf("settings from the phone: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(gate, "GET", "/api/settings", "", key); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"theme":"light"`) {
		t.Fatalf("settings read from the phone: %d", rec.Code)
	}
	// Reading the remote settings through the tunnel is refused, with a code the phone explains.
	if rec := do(gate, "GET", "/api/remote/tunnel", "", key); rec.Code != 403 || !strings.Contains(rec.Body.String(), "REMOTE_LOCAL_ONLY") {
		t.Fatalf("tunnel status from the phone: %d", rec.Code)
	}
	// The phone saves where its notifications go: only Google's push service.
	bad := `{"endpoint":"https://evil.example/x","keys":{"p256dh":"x","auth":"y"},"canDismiss":true}`
	if rec := do(gate, "PUT", "/api/phones/push", bad, key); rec.Code != 400 {
		t.Fatalf("push elsewhere: %d", rec.Code)
	}
	// A session cookie of the window does not count through the tunnel.
	tok, err := authSvc.OpenSession(context.Background(), user.ID, "t")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/auth/status", nil)
	req.RemoteAddr = "127.0.0.1:1"
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
	rr := httptest.NewRecorder()
	gate.ServeHTTP(rr, req)
	if rr.Code != 404 {
		t.Fatalf("window session through the tunnel: %d", rr.Code)
	}

	// Disconnected: the key no longer opens anything.
	if err := ph.Disconnect(context.Background(), user.ID, claimed.Data.PhoneID); err != nil {
		t.Fatal(err)
	}
	if rec := do(gate, "GET", "/api/phones/self", "", key); rec.Code != 404 || rec.Body.Len() != 0 {
		t.Fatalf("after disconnect: %d", rec.Code)
	}
}

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{
		"/api/x":        "/api/x",
		"/API//X/":      "/api/x",
		"/api/%2e%2e/x": "",
		"/api/a%2fb":    "",
		"/api/a%5cb":    "",
		"/":             "/",
		"api":           "",
	} {
		if got := cleanPath(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

// A phone reaches the agents' accounts and nothing else of /api/agents.
func TestPhoneAccountPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/agents/claude/accounts":                   true,
		"/api/agents/codex/accounts/active":             true,
		"/api/agents/claude/accounts/lavoro":            true,
		"/api/agents/claude/accounts/lavoro/login":      true,
		"/api/agents/codex/sessions/abc/account":        true,
		"/api/agents":                                   false,
		"/api/agents/claude/permissions":                false,
		"/api/agents/claude/mcp":                        false,
		"/api/agents/claude/update":                     false,
		"/api/agents/claude/accounts/a/login/x":         false,
		"/api/agents/cursor/accounts":                   false,
		"/api/agents/claude/sessions/abc/account/extra": false,
	} {
		if got := phoneAccountPath(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}
