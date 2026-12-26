package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestSidebarRoutes(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range []string{"p", "c"} {
		if _, err := db.Exec(`INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
			VALUES (?, 'claude', ?, 'C:\\w', '', '', '', '', 0, 0, 0)`, id+".jsonl", id); err != nil {
			t.Fatal(err)
		}
	}
	svc := auth.New(db)
	user, err := svc.Register(context.Background(), "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	token, _ := svc.OpenSession(context.Background(), user.ID, "test")
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	registerSidebar(mux, a, Deps{DB: db})

	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: token})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	cases := []struct {
		name, method, path, body string
		want                     int
	}{
		{"colour", "PUT", "/api/sidebar/color", `{"path":"C:\\w","color":"teal"}`, http.StatusNoContent},
		{"bad colour", "PUT", "/api/sidebar/color", `{"path":"C:\\w","color":"gold"}`, http.StatusBadRequest},
		{"nest", "PUT", "/api/sidebar/nest", `{"provider":"claude","sessionId":"c","parent":{"provider":"claude","sessionId":"p"}}`, http.StatusNoContent},
		{"cycle", "PUT", "/api/sidebar/nest", `{"provider":"claude","sessionId":"p","parent":{"provider":"claude","sessionId":"c"}}`, http.StatusConflict},
		{"unknown", "PUT", "/api/sidebar/nest", `{"provider":"claude","sessionId":"x","parent":{"provider":"claude","sessionId":"p"}}`, http.StatusNotFound},
	}
	for _, tc := range cases {
		if rec := do(tc.method, tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
	rec := do("GET", "/api/sidebar", "")
	var st sidebarState
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || len(st.Nests) != 1 || st.Colors["C:\\w"] != "teal" {
		t.Fatalf("state = %s (%v)", rec.Body.String(), err)
	}
	if rec := do("DELETE", "/api/sidebar/nest/claude/c", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("unnest: %d", rec.Code)
	}
	if rec := do("GET", "/api/sidebar", ""); !strings.Contains(rec.Body.String(), `"nests":[]`) || !strings.Contains(rec.Body.String(), `"favourites":[]`) {
		t.Fatalf("after unnest: %s", rec.Body.String())
	}
	if _, err := db.Exec(`INSERT INTO session_prefs (provider, session_id, pinned_at) VALUES ('claude', 'p', 1)`); err != nil {
		t.Fatal(err)
	}
	if rec := do("GET", "/api/sidebar", ""); !strings.Contains(rec.Body.String(), `"favourites":[{"provider":"claude","sessionId":"p","cwd":"C:\\\\w"}]`) {
		t.Fatalf("favourites: %s", rec.Body.String())
	}
}

// The running sessions follow the chat's events; GET /api/sidebar/live lists them with their folder.
func TestSidebarLive(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
		VALUES ('a.jsonl', 'claude', 'a', 'C:\\w', '', '', '', '', 0, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	svc := auth.New(db)
	user, err := svc.Register(context.Background(), "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	token, _ := svc.OpenSession(context.Background(), user.ID, "test")
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	h := &sidebarRoutes{auth: a, store: sidebar.New(db), db: db, live: sidebar.NewLive()}
	mux.Handle("GET /api/sidebar/live", a.RequireUser(http.HandlerFunc(h.running)))
	get := func() string {
		req := httptest.NewRequest("GET", "/api/sidebar/live", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: token})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	cases := []struct {
		name, event, want string
	}{
		{"nothing runs", "", `{"sessions":[]}`},
		{"working", `{"type":"activity","provider":"claude","sessionId":"a","state":"working"}`, `{"sessions":[{"provider":"claude","sessionId":"a","state":"working","cwd":"C:\\\\w"}]}`},
		{"waiting", `{"type":"activity","provider":"claude","sessionId":"a","state":"waiting"}`, `"state":"waiting"`},
		{"background", `{"type":"activity","provider":"claude","sessionId":"a","state":"idle","background":true}`, `"state":"idle","background":true`},
		{"closed", `{"type":"activity","provider":"claude","sessionId":"a","state":"idle","closed":true}`, `{"sessions":[]}`},
	}
	for _, tc := range cases {
		if tc.event != "" {
			h.live.Handle([]byte(tc.event))
		}
		if got := get(); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}
