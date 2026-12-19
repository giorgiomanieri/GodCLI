package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/remote"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/tailscale"
)

type fakeTailscale struct {
	mu    sync.Mutex
	st    tailscale.Status
	err   error
	calls []string
}

func (f *fakeTailscale) Status() tailscale.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakeTailscale) do(name string) (tailscale.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
	return f.st, f.err
}
func (f *fakeTailscale) Enable() (tailscale.Status, error)  { return f.do("enable") }
func (f *fakeTailscale) Disable() (tailscale.Status, error) { return f.do("disable") }

type tsEnv struct {
	main, ts, cf http.Handler
	cookie       string
	fake         *fakeTailscale
	ph           *phones.Service
}

func newTSEnv(t *testing.T) *tsEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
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
	// No Cloudflare address: pairing works only with Tailscale's.
	ph := phones.New(db, func() string { return "" })
	vapid, err := phones.LoadVAPID(filepath.Join(dir, "vapid.pem"))
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeTailscale{st: tailscale.Status{State: "off", Hostname: "pc.tail1234.ts.net", DownloadURL: tailscale.DownloadURL}}
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	(&remoteRoutes{auth: a, r: &Remote{Tunnel: remote.NewTunnel(dir), Phones: ph, Notifier: phones.NewNotifier(ph, vapid), VAPID: vapid}}).register(mux)
	(&tailscaleRoutes{auth: a, svc: fake, phones: ph}).register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "app") })
	h := secure(sameOrigin(mux))
	return &tsEnv{main: h, ts: tailscaleGate(ph, h), cf: Gate(ph, h), cookie: token, fake: fake, ph: ph}
}

type tsReq struct {
	method, path, body string
	session, phone     string
	login              string // Tailscale-User-Login
	headers            map[string]string
}

func (e *tsEnv) do(h http.Handler, q tsReq) *httptest.ResponseRecorder {
	var body io.Reader
	if q.body != "" {
		body = strings.NewReader(q.body)
	}
	req := httptest.NewRequest(q.method, q.path, body)
	req.Host = "pc.tail1234.ts.net"
	req.RemoteAddr = "127.0.0.1:4242" // tailscaled runs on this computer
	if q.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if q.session != "" {
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: q.session})
	}
	if q.phone != "" {
		req.AddCookie(&http.Cookie{Name: PhoneCookie, Value: q.phone})
	}
	if q.login != "" {
		req.Header.Set("Tailscale-User-Login", q.login)
		req.Header.Set("X-Forwarded-For", "100.64.0.7")
	}
	for k, v := range q.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTailscaleRoutesLocal(t *testing.T) {
	e := newTSEnv(t)
	if rec := e.do(e.main, tsReq{method: "GET", path: "/api/remote/tailscale"}); rec.Code != 401 {
		t.Fatalf("without a session: %d", rec.Code)
	}
	rec := e.do(e.main, tsReq{method: "GET", path: "/api/remote/tailscale", session: e.cookie})
	var st tailscale.Status
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil || st.State != "off" || st.DownloadURL == "" {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(e.main, tsReq{method: "POST", path: "/api/remote/tailscale/enable", session: e.cookie}); rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	// A page of another site cannot drive it.
	if rec := e.do(e.main, tsReq{method: "POST", path: "/api/remote/tailscale/disable", session: e.cookie, headers: map[string]string{"Origin": "https://evil.example"}}); rec.Code != 403 {
		t.Fatalf("cross-site: %d", rec.Code)
	}
	e.fake.err = tailscale.ErrPortBusy
	rec = e.do(e.main, tsReq{method: "POST", path: "/api/remote/tailscale/enable", session: e.cookie})
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "TAILSCALE_PORT_BUSY") {
		t.Fatalf("busy: %d %s", rec.Code, rec.Body.String())
	}
	e.fake.err = nil
	// No pairing until GodCLI is shared.
	rec = e.do(e.main, tsReq{method: "POST", path: "/api/remote/tailscale/pairing", session: e.cookie})
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "TAILSCALE_NOT_ON") {
		t.Fatalf("pairing while off: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.fake.calls) != 2 || e.fake.calls[0] != "enable" || e.fake.calls[1] != "enable" {
		t.Fatalf("calls %v", e.fake.calls)
	}
}

// Requests through tailscale serve come from loopback with tailscaled's headers:
// they go through the phone gate, never as this computer's own.
func TestTailscaleGate(t *testing.T) {
	e := newTSEnv(t)
	e.fake.st.State, e.fake.st.URL = "on", "https://pc.tail1234.ts.net"
	const login = "me@example.com"

	// On the main listener (serve pointed at it by hand) the session does not count.
	for _, p := range []string{"/api/remote/tailscale", "/api/phones"} {
		if rec := e.do(e.main, tsReq{method: "GET", path: p, session: e.cookie, login: login}); rec.Code == 200 {
			t.Fatalf("%s with Tailscale headers on the main listener: %d", p, rec.Code)
		}
	}
	rec := e.do(e.main, tsReq{method: "GET", path: "/api/auth/status", session: e.cookie, headers: map[string]string{"Tailscale-Funnel-Request": "?1"}})
	if !strings.Contains(rec.Body.String(), `"signedIn":false`) {
		t.Fatalf("funnel request signed in: %s", rec.Body.String())
	}

	rec = e.do(e.main, tsReq{method: "POST", path: "/api/remote/tailscale/pairing", session: e.cookie})
	var pair struct {
		URI       string `json:"uri"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &pair) != nil || !strings.HasPrefix(pair.URI, "godcli://pair?host=pc.tail1234.ts.net&code=") || pair.ExpiresAt == 0 {
		t.Fatalf("pairing: %d %s", rec.Code, rec.Body.String())
	}
	code := pair.URI[strings.Index(pair.URI, "code=")+5:]

	// Without tailscaled's identity, or from Funnel, nothing is there, the claim included.
	claim := `{"code":"` + code + `","name":"Pixel"}`
	for _, q := range []tsReq{
		{method: "POST", path: "/api/phones/claim", body: claim},
		{method: "POST", path: "/api/phones/claim", body: claim, login: login, headers: map[string]string{"Tailscale-Funnel-Request": "?1"}},
		{method: "GET", path: "/", login: login},
	} {
		if rec := e.do(e.ts, q); rec.Code != 404 || rec.Body.Len() != 0 {
			t.Fatalf("%s %s: %d %q", q.method, q.path, rec.Code, rec.Body.String())
		}
	}
	rec = e.do(e.ts, tsReq{method: "POST", path: "/api/phones/claim", body: claim, login: login})
	var claimed struct {
		Data struct{ Key, PhoneID string } `json:"data"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &claimed) != nil || claimed.Data.Key == "" {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	key := claimed.Data.Key
	if rec := e.do(e.ts, tsReq{method: "GET", path: "/api/auth/status", phone: key, login: login}); !strings.Contains(rec.Body.String(), `"signedIn":true`) {
		t.Fatalf("paired phone: %s", rec.Body.String())
	}
	if rec := e.do(e.ts, tsReq{method: "GET", path: "/", phone: key, login: login}); rec.Code != 200 || rec.Body.String() != "app" {
		t.Fatalf("page: %d", rec.Code)
	}
	// The same refusals as through the tunnel, Tailscale's own settings included.
	for _, q := range []tsReq{
		{method: "GET", path: "/api/remote/tailscale"},
		{method: "POST", path: "/api/remote/tailscale/enable"},
		{method: "POST", path: "/api/remote/tailscale/disable"},
		{method: "POST", path: "/api/remote/tailscale/pairing"},
		{method: "POST", path: "/api/phones/pairing"},
		{method: "POST", path: "/api/hooks/x"},
		{method: "GET", path: "/api/auth/launch"},
	} {
		q.phone, q.login = key, login
		// Remote settings are refused with a code; anything else does not exist there.
		rec := e.do(e.ts, q)
		localOnly := rec.Code == 403 && strings.Contains(rec.Body.String(), "REMOTE_LOCAL_ONLY")
		if rec.Code != 404 && !(localOnly && strings.HasPrefix(q.path, "/api/remote/")) {
			t.Fatalf("%s %s from a phone: %d %s", q.method, q.path, rec.Code, rec.Body.String())
		}
	}
	if len(e.fake.calls) != 0 {
		t.Fatalf("a phone changed Tailscale: %v", e.fake.calls)
	}
	// The Cloudflare gate refuses them too.
	if rec := e.do(e.cf, tsReq{method: "GET", path: "/api/remote/tailscale", phone: key}); rec.Code != 403 {
		t.Fatalf("through the tunnel: %d", rec.Code)
	}
}

// Wrong codes are counted by the caller tailscaled names, whatever it says about itself.
func TestTailscaleClaimLimit(t *testing.T) {
	e := newTSEnv(t)
	got429 := false
	for i := 0; i < 8; i++ {
		rec := e.do(e.ts, tsReq{method: "POST", path: "/api/phones/claim", body: `{"code":"wrong-code-wrong-code1","name":"p"}`, login: "x@example.com",
			headers: map[string]string{"Cf-Connecting-Ip": "203.0.113." + strconv.Itoa(i)}})
		if rec.Code == 429 {
			got429 = true
			break
		}
		if rec.Code != 403 {
			t.Fatalf("claim %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if !got429 {
		t.Fatal("a spoofed address escaped the limit")
	}
}

func TestLastForwarded(t *testing.T) {
	for in, want := range map[string]string{"": "", "100.64.0.7": "100.64.0.7", "1.2.3.4, 100.64.0.7": "100.64.0.7", "evil": "", "1.2.3.4, fd7a:115c:a1e0::5": "fd7a:115c:a1e0::5"} {
		r := httptest.NewRequest("GET", "/", nil)
		if in != "" {
			r.Header.Set("X-Forwarded-For", in)
		}
		if got := lastForwarded(r); got != want {
			t.Fatalf("%q: %q", in, got)
		}
	}
}

// Without remote access or a data folder the block registers nothing.
func TestRegisterTailscaleNeedsRemote(t *testing.T) {
	mux := http.NewServeMux()
	registerTailscale(mux, &authRoutes{}, Deps{})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/remote/tailscale", nil))
	if rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
}
