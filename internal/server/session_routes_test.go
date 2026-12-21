package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestSessionManagementRoutes(t *testing.T) {
	root := t.TempDir()
	roots := catalog.Roots{ClaudeProjects: filepath.Join(root, "projects"), CodexSessions: filepath.Join(root, "codex", "sessions")}
	sid := "88888888-8888-8888-8888-888888888888"
	path := filepath.Join(roots.ClaudeProjects, "D--x", sid+".jsonl")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(strings.ReplaceAll(`{"type":"user","uuid":"u","parentUuid":null,"sessionId":"SID","cwd":"D:\\x","timestamp":"2026-12-19T09:00:00.000Z","message":{"role":"user","content":"accendi la modalità scura"}}
{"type":"assistant","uuid":"a","parentUuid":"u","sessionId":"SID","cwd":"D:\\x","timestamp":"2026-12-19T09:00:01.000Z","message":{"role":"assistant","id":"m1","model":"claude-opus-4-5","content":[{"type":"text","text":"fatto"}],"usage":{"input_tokens":3,"output_tokens":1,"cache_read_input_tokens":100,"cache_creation_input_tokens":0}}}
`, "SID", sid)), 0o644)

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cat := catalog.New(db, roots)
	ctx := context.Background()
	cat.Scan(ctx)
	cat.IndexSearch(ctx)
	svc := auth.New(db)
	user, err := svc.Register(ctx, "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := svc.OpenSession(ctx, user.ID, "t")
	if err != nil {
		t.Fatal(err)
	}
	running, ends, ended := true, false, 0
	mux := http.NewServeMux()
	(&catalogRoutes{auth: &authRoutes{svc: svc}, cat: cat, running: func(p, id string) bool { return running && p == "claude" && id == sid },
		end: func(p, id string) bool {
			ended++
			if _, err := os.Stat(path); err != nil {
				t.Errorf("the file went before the CLI: %v", err)
			}
			running = !ends
			return ends
		}}).register(mux)
	h := sameOrigin(mux)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, r)
		req.Host = "127.0.0.1:3021"
		req.Header.Set("Origin", "http://127.0.0.1:3021")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	base := "/api/sessions/claude/" + sid

	rec := do("GET", base+"/messages", "")
	var page struct {
		ServerNow int64
		Context   *struct{ Used, Total int64 }
		Cache     *struct{ LastRequestAt, TTLMs int64 }
		Messages  []json.RawMessage
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.ServerNow == 0 || len(page.Messages) == 0 ||
		page.Context == nil || page.Context.Used != 103 || page.Cache == nil {
		t.Fatalf("messages: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", base, `{"title":"Nuovo","pinned":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"customTitle":"Nuovo"`) || !strings.Contains(rec.Body.String(), `"pinned":true`) {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", "/api/sessions/claude/nope", `{"pinned":true}`); rec.Code != 404 || !strings.Contains(rec.Body.String(), "SESSION_NOT_FOUND") {
		t.Fatalf("patch unknown: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", base, `{"color":"red"}`); rec.Code != 400 {
		t.Fatalf("patch with an unknown field: %d", rec.Code)
	}
	if rec := do("PATCH", "/api/projects", `{"path":"D:\\x","archived":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"archived":true`) {
		t.Fatalf("patch project: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", "/api/projects", `{"path":"D:\\nope","pinned":true}`); rec.Code != 404 || !strings.Contains(rec.Body.String(), "PROJECT_NOT_FOUND") {
		t.Fatalf("patch unknown project: %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/api/archived", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"projects":[{`) || !strings.Contains(rec.Body.String(), `"sessions":[]`) {
		t.Fatalf("archived: %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/api/search?q=modalita", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), sid) {
		t.Fatalf("search: %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/api/search?q=m", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"results":[]`) {
		t.Fatalf("short search: %d %s", rec.Code, rec.Body)
	}

	if rec := do("DELETE", base, ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), "SESSION_RUNNING") {
		t.Fatalf("delete of a session that does not close: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file gone while running: %v", err)
	}
	ends = true
	if rec := do("DELETE", base, ""); rec.Code != 204 || running || ended != 2 {
		t.Fatalf("delete of an open session: %d %s (ended %d)", rec.Code, rec.Body, ended)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
	if rec := do("DELETE", base, ""); rec.Code != 404 || !strings.Contains(rec.Body.String(), "SESSION_NOT_FOUND") {
		t.Fatalf("delete again: %d %s", rec.Code, rec.Body)
	}
	if rec := do("DELETE", "/api/sessions/other/x", ""); rec.Code != 404 {
		t.Fatalf("delete of an unknown provider: %d", rec.Code)
	}
}
