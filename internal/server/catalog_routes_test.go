package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestSubagentRoutes(t *testing.T) {
	root := t.TempDir()
	roots := catalog.Roots{ClaudeProjects: filepath.Join(root, "projects"), CodexSessions: filepath.Join(root, "codex", "sessions")}
	sid := "99999999-9999-9999-9999-999999999999"
	put := func(rel, body string) {
		p := filepath.Join(roots.ClaudeProjects, "C--x", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(strings.ReplaceAll(body, "SID", sid)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(sid+".jsonl", `{"type":"user","uuid":"u","parentUuid":null,"sessionId":"SID","cwd":"D:\\x","timestamp":"2026-12-19T09:00:00.000Z","message":{"role":"user","content":"hi"}}`)
	put(filepath.Join(sid, "subagents", "agent-a1.jsonl"), `{"type":"user","uuid":"s","parentUuid":null,"isSidechain":true,"sessionId":"SID","timestamp":"2026-12-19T09:00:01.000Z","message":{"role":"user","content":"job"}}`)

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cat := catalog.New(db, roots)
	if _, err := cat.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc := auth.New(db)
	h := New(Deps{Web: fstest.MapFS{"index.html": {Data: []byte("app")}}, Auth: svc, Catalog: cat})
	get := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Host = "127.0.0.1:3021"
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	base := "/api/sessions/claude/" + sid + "/subagents"
	if rec := get(base, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", rec.Code)
	}
	req := httptest.NewRequest("POST", "/api/auth/register", strings.NewReader(`{"username":"owner","password":"a long password"}`))
	req.Host = "127.0.0.1:3021"
	req.Header.Set("Origin", "http://127.0.0.1:3021")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("register: %d", rec.Code)
	}
	cookie := rec.Result().Cookies()[0]

	rec = get(base, cookie)
	var list []catalog.Subagent
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 || list[0].AgentID != "a1" || list[0].Total != 1 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if rec := get(base+"/a1/messages?limit=10", cookie); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"content":"job"`) {
		t.Fatalf("messages: %d %s", rec.Code, rec.Body)
	}
	if rec := get(base+"/a1/messages", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("messages without a session: %d", rec.Code)
	}
	for path, want := range map[string]int{
		base + "/a..b/messages":                            http.StatusBadRequest,
		base + "/" + strings.Repeat("a", 81) + "/messages": http.StatusBadRequest,
		base + "/nope/messages":                            http.StatusNotFound,
		"/api/sessions/claude/unknown/subagents":           http.StatusNotFound,
	} {
		if rec := get(path, cookie); rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
}
