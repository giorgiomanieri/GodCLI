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
	"sync"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/store"
)

type extrasFakeSender struct {
	mu    sync.Mutex
	texts []string
}

func (f *extrasFakeSender) Send(_ context.Context, r chat.SendRequest) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.texts = append(f.texts, r.Text)
	id := r.SessionID
	if id == "" {
		id = "new-1"
	}
	return id, "t1", nil
}
func (f *extrasFakeSender) TerminalOf(string, string) string { return "" }

type extrasEnv struct {
	h       http.Handler
	db      *sql.DB
	cookie  string
	userID  int64
	project string
	sender  *extrasFakeSender
	ex      *extrasServices
}

func newExtrasEnv(t *testing.T) *extrasEnv {
	t.Helper()
	db, err := store.Open(t.TempDir())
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
	project := t.TempDir()
	_, err = db.Exec(`INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
		VALUES (?, 'claude', 's1', ?, 'Sessione', '2026-12-19T10:00:00Z', '2026-12-19T10:00:00Z', 'm', 0, 0, 0)`, project+"/s1.jsonl", project)
	if err != nil {
		t.Fatal(err)
	}
	sender := &extrasFakeSender{}
	ex := newExtras(db, sender, nil, nil)
	ex.projects = func(context.Context) ([]catalog.Project, error) {
		return []catalog.Project{{Path: project, Name: filepath.Base(project)}}, nil
	}
	ex.sessionsOf = func(_ context.Context, p string) ([]catalog.Session, error) {
		if p != project {
			return nil, nil
		}
		return []catalog.Session{{Provider: "claude", ID: "s1", Title: "Sessione", Cwd: project}}, nil
	}
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	registerExtrasWith(mux, a, ex)
	return &extrasEnv{h: secure(sameOrigin(mux)), db: db, cookie: SessionCookie + "=" + token, userID: user.ID, project: project, sender: sender, ex: ex}
}

func (e *extrasEnv) req(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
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

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return v
}

func TestExtrasNeedUser(t *testing.T) {
	e := newExtrasEnv(t)
	for _, p := range []string{"/api/extras/sessions/claude/s1/queue", "/api/extras/scheduled", "/api/extras/voice", "/api/extras/coda", "/api/extras/apikeys", "/api/extras/webhooks"} {
		if rec := e.req("GET", p, "", map[string]string{"Cookie": ""}); rec.Code != 401 {
			t.Fatalf("%s without session: %d", p, rec.Code)
		}
	}
	if rec := e.req("POST", "/api/extras/sessions/claude/s1/queue", `{"text":"x"}`, map[string]string{"Origin": "https://evil.example"}); rec.Code != 403 {
		t.Fatalf("cross-site: %d", rec.Code)
	}
}

func TestExtrasQueueRoutes(t *testing.T) {
	e := newExtrasEnv(t)
	rec := e.req("POST", "/api/extras/sessions/claude/s1/queue", `{"text":"uno"}`, nil)
	if rec.Code != 201 {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	a := decode[map[string]any](t, rec)
	e.req("POST", "/api/extras/sessions/claude/s1/queue", `{"text":"due"}`, nil)
	list := decode[struct {
		Items []struct {
			ID   int64
			Text string
		}
	}](t, e.req("GET", "/api/extras/sessions/claude/s1/queue", "", nil))
	if len(list.Items) != 2 {
		t.Fatalf("list: %+v", list)
	}
	order := `{"ids":[` + jsonInt(list.Items[1].ID) + "," + jsonInt(list.Items[0].ID) + `]}`
	if rec := e.req("PUT", "/api/extras/sessions/claude/s1/queue", order, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"due"`) {
		t.Fatalf("order: %d %s", rec.Code, rec.Body)
	}
	id := jsonInt(int64(a["id"].(float64)))
	if rec := e.req("PATCH", "/api/extras/queue/"+id, `{"text":"uno bis"}`, nil); rec.Code != 200 {
		t.Fatalf("edit: %d", rec.Code)
	}
	if rec := e.req("DELETE", "/api/extras/queue/"+id, "", nil); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	cases := []struct {
		method, path, body string
		code               int
		ecode              string
	}{
		{"POST", "/api/extras/sessions/claude/..%2fx/queue", `{"text":"x"}`, 404, "SESSION_NOT_FOUND"},
		{"POST", "/api/extras/sessions/gemini/s1/queue", `{"text":"x"}`, 404, "SESSION_NOT_FOUND"},
		{"POST", "/api/extras/sessions/claude/unknown/queue", `{"text":"x"}`, 404, "SESSION_NOT_FOUND"},
		{"POST", "/api/extras/sessions/claude/s1/queue", `{"text":"  "}`, 400, "TEXT_EMPTY"},
		{"POST", "/api/extras/sessions/claude/s1/queue", `{"text":"x","admin":true}`, 400, ""},
		{"PATCH", "/api/extras/queue/abc", `{"text":"x"}`, 404, "NOT_FOUND"},
		{"DELETE", "/api/extras/queue/999", "", 404, "NOT_FOUND"},
		{"PUT", "/api/extras/sessions/claude/s1/queue", `{"ids":[1,1]}`, 400, "ORDER_INVALID"},
	}
	for _, c := range cases {
		rec := e.req(c.method, c.path, c.body, nil)
		if rec.Code != c.code || (c.ecode != "" && !strings.Contains(rec.Body.String(), c.ecode)) {
			t.Fatalf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestExtrasScheduledAndDraftRoutes(t *testing.T) {
	e := newExtrasEnv(t)
	at := time.Now().Add(time.Hour).Format(time.RFC3339)
	rec := e.req("POST", "/api/extras/scheduled", `{"provider":"claude","sessionId":"s1","text":"dopo","at":"`+at+`"}`, nil)
	if rec.Code != 201 {
		t.Fatalf("schedule: %d %s", rec.Code, rec.Body)
	}
	s := decode[map[string]any](t, rec)
	id := jsonInt(int64(s["id"].(float64)))
	if rec := e.req("GET", "/api/extras/scheduled?provider=claude&sessionId=s1", "", nil); !strings.Contains(rec.Body.String(), "dopo") {
		t.Fatalf("list: %s", rec.Body)
	}
	if rec := e.req("GET", "/api/extras/scheduled", "", nil); !strings.Contains(rec.Body.String(), "dopo") {
		t.Fatalf("list all: %s", rec.Body)
	}
	later := time.Now().Add(3 * time.Hour).Format(time.RFC3339)
	if rec := e.req("PATCH", "/api/extras/scheduled/"+id, `{"at":"`+later+`"}`, nil); rec.Code != 200 {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("DELETE", "/api/extras/scheduled/"+id, "", nil); rec.Code != 204 {
		t.Fatalf("cancel: %d", rec.Code)
	}
	if rec := e.req("PATCH", "/api/extras/scheduled/"+id, `{"text":"x"}`, nil); rec.Code != 409 {
		t.Fatalf("edit cancelled: %d", rec.Code)
	}
	past := time.Now().Add(-time.Hour).Format(time.RFC3339)
	for _, body := range []string{
		`{"provider":"claude","sessionId":"s1","text":"x","at":"` + past + `"}`,
		`{"provider":"claude","sessionId":"s1","text":"x","at":"domani"}`,
		`{"provider":"claude","sessionId":"s1","text":"x","at":"2026-12-19T10:00:00"}`,
	} {
		if rec := e.req("POST", "/api/extras/scheduled", body, nil); rec.Code != 400 || !strings.Contains(rec.Body.String(), "TIME_INVALID") {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := e.req("PUT", "/api/extras/drafts", `{"key":"claude:s1","text":"bozza"}`, nil); rec.Code != 204 {
		t.Fatalf("draft put: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/drafts?key=claude:s1", "", nil); !strings.Contains(rec.Body.String(), "bozza") {
		t.Fatalf("draft get: %s", rec.Body)
	}
	if rec := e.req("GET", "/api/extras/drafts", "", nil); rec.Code != 400 {
		t.Fatalf("draft without key: %d", rec.Code)
	}
}

// fromPhone marks a request as coming through the tunnel from a paired phone.
func (e *extrasEnv) fromPhone(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "phone.example"
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), tunnelKey{}, true)
	ctx = context.WithValue(ctx, phoneKey{}, phones.Identity{PhoneID: "p1", UserID: e.userID})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

func TestExtrasFromTheTunnel(t *testing.T) {
	e := newExtrasEnv(t)
	// The phone may queue, schedule, dictate, read the work queue…
	for _, c := range [][3]string{
		{"GET", "/api/extras/sessions/claude/s1/queue", ""},
		{"POST", "/api/extras/sessions/claude/s1/queue", `{"text":"dal telefono"}`},
		{"GET", "/api/extras/voice", ""},
		{"GET", "/api/extras/coda", ""},
	} {
		if rec := e.fromPhone(c[0], c[1], c[2]); rec.Code >= 300 {
			t.Fatalf("phone %s %s: %d %s", c[0], c[1], rec.Code, rec.Body)
		}
	}
	// …but never sees API keys, webhooks or the agent API.
	for _, c := range [][3]string{
		{"GET", "/api/extras/apikeys", ""},
		{"POST", "/api/extras/apikeys", `{"name":"x"}`},
		{"GET", "/api/extras/webhooks", ""},
		{"POST", "/api/extras/webhooks", `{"url":"http://127.0.0.1/"}`},
		{"POST", "/api/extras/webhooks/1/test", ""},
		{"GET", "/api/extras/agent/capabilities", ""},
		{"POST", "/api/extras/agent/runs", `{}`},
	} {
		if rec := e.fromPhone(c[0], c[1], c[2]); rec.Code != 404 || rec.Body.Len() != 0 {
			t.Fatalf("phone %s %s: %d %s", c[0], c[1], rec.Code, rec.Body)
		}
	}
}

func TestExtrasAPIKeysAndAgentAPI(t *testing.T) {
	e := newExtrasEnv(t)
	rec := e.req("POST", "/api/extras/apikeys", `{"name":"ci"}`, nil)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	created := decode[struct {
		Key    struct{ ID int64 }
		Secret string
	}](t, rec)
	if list := e.req("GET", "/api/extras/apikeys", "", nil).Body.String(); strings.Contains(list, created.Secret) {
		t.Fatal("the list shows the key")
	}
	bearerH := map[string]string{"Authorization": "Bearer " + created.Secret, "Cookie": "", "Origin": ""}
	if rec := e.req("GET", "/api/extras/agent/capabilities", "", map[string]string{"Cookie": "", "Origin": ""}); rec.Code != 401 {
		t.Fatalf("no key: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/agent/capabilities", "", map[string]string{"Authorization": "Bearer gdk_wrongwrongwrongwrong", "Cookie": ""}); rec.Code != 401 {
		t.Fatalf("wrong key: %d", rec.Code)
	}
	// A user session is not an API key, and an API key is not a session.
	token := strings.TrimPrefix(e.cookie, SessionCookie+"=")
	if rec := e.req("GET", "/api/extras/agent/capabilities", "", map[string]string{"Authorization": "Bearer " + token, "Cookie": ""}); rec.Code != 401 {
		t.Fatalf("session as key: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/voice", "", bearerH); rec.Code != 401 {
		t.Fatalf("key as session: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/agent/capabilities", "", bearerH); rec.Code != 200 {
		t.Fatalf("capabilities: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/agent/projects", "", bearerH); !strings.Contains(rec.Body.String(), filepath.Base(e.project)) {
		t.Fatalf("projects: %s", rec.Body)
	}
	pj, _ := json.Marshal(e.project)
	other, _ := json.Marshal(t.TempDir())
	if rec := e.req("POST", "/api/extras/agent/runs", `{"projectPath":`+string(other)+`,"message":"x"}`, bearerH); rec.Code != 403 {
		t.Fatalf("unknown project: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("POST", "/api/extras/agent/runs", `{"projectPath":`+string(pj)+`,"sessionId":"s1","message":"x"}`, bearerH); rec.Code != 400 {
		t.Fatalf("session without provider: %d %s", rec.Code, rec.Body)
	}
	rec = e.req("POST", "/api/extras/agent/runs", `{"projectPath":`+string(pj)+`,"provider":"claude","sessionId":"s1","message":"fai i test"}`, bearerH)
	if rec.Code != 202 {
		t.Fatalf("run: %d %s", rec.Code, rec.Body)
	}
	run := decode[struct{ ID, Status, SessionID string }](t, rec)
	if run.Status != "running" || run.SessionID != "s1" || e.sender.texts[0] != "fai i test" {
		t.Fatalf("run: %+v %v", run, e.sender.texts)
	}
	if rec := e.req("GET", "/api/extras/agent/runs/"+run.ID, "", bearerH); rec.Code != 200 {
		t.Fatalf("get run: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/agent/runs/run_nope", "", bearerH); rec.Code != 404 {
		t.Fatalf("unknown run: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/agent/sessions/claude/s1", "", bearerH); rec.Code != 200 {
		t.Fatalf("session: %d %s", rec.Code, rec.Body)
	}
	id := jsonInt(created.Key.ID)
	if rec := e.req("PATCH", "/api/extras/apikeys/"+id, `{"active":false}`, nil); rec.Code != 200 {
		t.Fatalf("disable: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/extras/agent/capabilities", "", bearerH); rec.Code != 401 {
		t.Fatalf("disabled key: %d", rec.Code)
	}
	if rec := e.req("DELETE", "/api/extras/apikeys/"+id, "", nil); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
}

func TestExtrasWebhookRoutes(t *testing.T) {
	got := make(chan *http.Request, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r }))
	defer srv.Close()
	e := newExtrasEnv(t)
	rec := e.req("POST", "/api/extras/webhooks", `{"name":"n8n","url":"`+srv.URL+`","kinds":["turnDone"]}`, nil)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), "whsec_") {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if list := e.req("GET", "/api/extras/webhooks", "", nil).Body.String(); strings.Contains(list, "whsec_") {
		t.Fatal("the list shows the secret")
	}
	if rec := e.req("POST", "/api/extras/webhooks/1/test", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test: %d %s", rec.Code, rec.Body)
	}
	if r := <-got; r.Header.Get("X-GodCLI-Signature") == "" {
		t.Fatal("unsigned")
	}
	if rec := e.req("POST", "/api/extras/webhooks", `{"url":"http://169.254.169.254/latest/meta-data"}`, nil); rec.Code != 400 {
		t.Fatalf("metadata address: %d", rec.Code)
	}
	if rec := e.req("DELETE", "/api/extras/webhooks/1", "", nil); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
}

func TestExtrasCodaRoutes(t *testing.T) {
	e := newExtrasEnv(t)
	dir := filepath.Join(e.project, ".codecli", "coda")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "s1.json"), []byte(`{"nome":"Front","compiti":[{"id":"c1","testo":"menu","stato":"inCorso"}],"attesa":["rivedi"]}`), 0o644)
	rec := e.req("GET", "/api/extras/coda", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"provider":"claude"`) || !strings.Contains(rec.Body.String(), "rivedi") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	pj, _ := json.Marshal(e.project)
	if rec := e.req("POST", "/api/extras/coda/task", `{"projectPath":`+string(pj)+`,"sessionId":"s1","taskId":"c1","action":"pause"}`, nil); rec.Code != 200 {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	if len(e.sender.texts) != 1 || e.sender.texts[0] != "[GodCLI queue] pause c1" {
		t.Fatalf("sent: %v", e.sender.texts)
	}
	other, _ := json.Marshal(t.TempDir())
	cases := []struct {
		body string
		code int
	}{
		{`{"projectPath":` + string(other) + `,"sessionId":"s1","taskId":"c1","action":"pause"}`, 404},
		{`{"projectPath":` + string(pj) + `,"sessionId":"../s1","taskId":"c1","action":"pause"}`, 404},
		{`{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c9","action":"pause"}`, 404},
		{`{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c1","action":"delete"}`, 400},
		{`{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c1; rm","action":"pause"}`, 400},
	}
	for _, c := range cases {
		if rec := e.req("POST", "/api/extras/coda/task", c.body, nil); rec.Code != c.code {
			t.Fatalf("%s: %d %s", c.body, rec.Code, rec.Body)
		}
	}
	if rec := e.req("POST", "/api/extras/coda/hide", `{"projectPath":`+string(pj)+`,"source":"s1","item":"rivedi"}`, nil); rec.Code != 200 {
		t.Fatalf("hide: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("GET", "/api/extras/coda", "", nil); strings.Contains(rec.Body.String(), "rivedi") {
		t.Fatalf("hidden item shown: %s", rec.Body)
	}
	if rec := e.req("POST", "/api/extras/coda/hide", `{"projectPath":`+string(pj)+`,"source":"..\\..\\x","item":"y"}`, nil); rec.Code != 400 {
		t.Fatalf("bad source: %d", rec.Code)
	}
}

func TestExtrasSideAndVoiceRefusals(t *testing.T) {
	e := newExtrasEnv(t)
	if rec := e.req("POST", "/api/extras/side", `{"provider":"claude","sessionId":"unknown","question":"x"}`, nil); rec.Code != 404 {
		t.Fatalf("side unknown session: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("POST", "/api/extras/side", `{"provider":"claude","sessionId":"s1","question":" "}`, nil); rec.Code != 400 {
		t.Fatalf("side empty: %d", rec.Code)
	}
	if rec := e.req("PUT", "/api/extras/voice", `{"baseUrl":"http://169.254.169.254/"}`, nil); rec.Code != 400 {
		t.Fatalf("voice metadata: %d", rec.Code)
	}
	rec := e.req("PUT", "/api/extras/voice", `{"baseUrl":"http://127.0.0.1:1/v1","apiKey":"sk-very-secret"}`, nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "sk-very-secret") || !strings.Contains(rec.Body.String(), `"apiKeySet":true`) {
		t.Fatalf("voice put: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("POST", "/api/extras/voice/transcribe", "not multipart", nil); rec.Code != 400 {
		t.Fatalf("transcribe: %d", rec.Code)
	}
	if rec := e.req("POST", "/api/extras/voice/speech", `{"text":"ciao"}`, nil); rec.Code != 400 {
		t.Fatalf("speech while off: %d %s", rec.Code, rec.Body)
	}
}
