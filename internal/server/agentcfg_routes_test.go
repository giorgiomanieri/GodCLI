package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestAgentConfigRoutes(t *testing.T) {
	t.Setenv(agentcfg.CodeModeEnv, "")
	root := t.TempDir()
	home := filepath.Join(root, "home")
	proj := filepath.Join(root, "proj")
	os.MkdirAll(home, 0o700)
	os.MkdirAll(proj, 0o700)
	roots := catalog.Roots{ClaudeProjects: filepath.Join(root, "projects"), CodexSessions: filepath.Join(root, "codex", "sessions")}
	cwd, _ := json.Marshal(proj)
	tr := filepath.Join(roots.ClaudeProjects, "x", "99999999-9999-9999-9999-999999999999.jsonl")
	os.MkdirAll(filepath.Dir(tr), 0o700)
	os.WriteFile(tr, []byte(`{"type":"user","uuid":"u","parentUuid":null,"sessionId":"99999999-9999-9999-9999-999999999999","cwd":`+string(cwd)+`,"timestamp":"2026-12-19T09:00:00.000Z","message":{"role":"user","content":"ciao"}}
`), 0o600)

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	cat := catalog.New(db, roots)
	cat.Scan(ctx)
	authSvc := auth.New(db)
	u, _ := authSvc.Register(ctx, "owner", "a long password")
	tok, _ := authSvc.OpenSession(ctx, u.ID, "t")
	svc := &agentcfg.Service{DB: db, Trash: os.RemoveAll,
		Dirs: agentcfg.Dirs{Home: home, DataDir: filepath.Join(root, "data"), ClaudeDir: filepath.Join(home, ".claude"),
			ClaudeJSON: filepath.Join(home, ".claude.json"), CodexDir: filepath.Join(home, ".codex")},
		HookSettings: filepath.Join(root, "data", "claude-hooks-settings.json"),
		RunCLI: func(_ context.Context, provider string, env []string, args ...string) ([]byte, error) {
			return []byte("[]"), nil
		}}
	mux := http.NewServeMux()
	registerAgentConfigWith(mux, &authRoutes{svc: authSvc}, Deps{Catalog: cat}, svc)
	h := sameOrigin(mux)

	do := func(method, path string, body io.Reader, contentType string, signed bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		req.Host = "127.0.0.1:3094"
		req.Header.Set("Origin", "http://127.0.0.1:3094")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if signed {
			req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	js := func(method, path, body string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		return do(method, path, r, "application/json", true)
	}
	expect := func(rec *httptest.ResponseRecorder, status int, contains string) {
		t.Helper()
		if rec.Code != status || !strings.Contains(rec.Body.String(), contains) {
			t.Fatalf("got %d %s, want %d with %q", rec.Code, rec.Body.String(), status, contains)
		}
	}
	q := "?project=" + strings.ReplaceAll(proj, `\`, "%5C")

	expect(do("GET", "/api/agents/claude/accounts", nil, "", false), 401, "")
	expect(js("GET", "/api/agents/gemini/accounts", ""), 404, "NOT_FOUND")
	expect(js("GET", "/api/agents/claude/accounts", ""), 200, `"active":"default"`)
	expect(js("POST", "/api/agents/codex/accounts", `{"name":"work","login":false}`), 200, `"name":"work"`)
	expect(js("POST", "/api/agents/codex/accounts", `{"name":"Work/../x","login":false}`), 400, "ACCOUNT_NAME_INVALID")
	expect(js("POST", "/api/agents/codex/accounts", `{"name":"x","extra":1}`), 400, "invalid request body")
	expect(js("PUT", "/api/agents/codex/accounts/active", `{"name":"work"}`), 200, `"active":"work"`)
	expect(js("PUT", "/api/agents/codex/accounts/active", `{"name":"nobody"}`), 404, "NOT_FOUND")
	expect(js("DELETE", "/api/agents/codex/accounts/default", ""), 400, "ACCOUNT_DEFAULT")
	expect(js("POST", "/api/agents/codex/accounts/nobody/login", ""), 404, "NOT_FOUND")
	expect(js("DELETE", "/api/agents/codex/accounts/work", ""), 204, "")
	sid := "/api/agents/claude/sessions/99999999-9999-9999-9999-999999999999/account"
	expect(js("GET", sid, ""), 200, `"account":"default"`)
	expect(js("GET", "/api/agents/claude/sessions/nope/account", ""), 404, "NOT_FOUND")
	expect(js("PUT", sid, `{"name":"default"}`), 200, `"moved":false`)
	expect(js("PUT", sid, `{"name":"nobody"}`), 404, "NOT_FOUND")

	// Permissions.
	expect(js("PUT", "/api/agents/claude/permissions", `{"scope":"user","allow":["Read"]}`), 200, `"allow":["Read"]`)
	pj, _ := json.Marshal(map[string]any{"scope": "project", "project": proj, "deny": []string{"Bash(rm:*)"}})
	expect(js("PUT", "/api/agents/claude/permissions", string(pj)), 200, "Bash(rm:*)")
	unknown, _ := json.Marshal(map[string]any{"scope": "project", "project": home})
	expect(js("PUT", "/api/agents/claude/permissions", string(unknown)), 403, "PROJECT_UNKNOWN")
	expect(js("GET", "/api/agents/claude/permissions"+q, ""), 200, `"scope":"local"`)
	expect(js("PUT", "/api/agents/codex/permissions", `{"approvalPolicy":"never","sandboxMode":"read-only"}`), 200, `"approvalPolicy":"never"`)
	expect(js("PUT", "/api/agents/codex/permissions", `{"approvalPolicy":"sometimes"}`), 400, "POLICY_INVALID")

	// MCP servers: secrets never come back.
	expect(js("POST", "/api/agents/claude/mcp", `{"scope":"user","name":"db","transport":"stdio","command":"npx","args":["db-mcp"],"env":{"DB_PASSWORD":"hunter2"}}`), 200, `"name":"db"`)
	rec := js("GET", "/api/agents/claude/mcp", "")
	expect(rec, 200, "DB_PASSWORD")
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatal("secret returned")
	}
	expect(js("POST", "/api/agents/claude/mcp", `{"scope":"user","name":"db","transport":"stdio","command":"x"}`), 409, "MCP_EXISTS")
	expect(js("PATCH", "/api/agents/claude/mcp/db", `{"enabled":false}`), 400, "MCP_NO_TOGGLE")
	expect(js("DELETE", "/api/agents/claude/mcp/user/db", ""), 204, "")
	expect(js("POST", "/api/agents/codex/mcp", `{"name":"web","transport":"http","url":"https://example.com/mcp"}`), 200, `"transport":"http"`)
	expect(js("PATCH", "/api/agents/codex/mcp/web", `{"enabled":false}`), 200, `"enabled":false`)

	// Skills: a .zip upload, and one that tries to write outside.
	upload := func(entries map[string]string) *httptest.ResponseRecorder {
		var zbuf bytes.Buffer
		zw := zip.NewWriter(&zbuf)
		for n, b := range entries {
			w, _ := zw.Create(n)
			w.Write([]byte(b))
		}
		zw.Close()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		mw.WriteField("scope", "user")
		fw, _ := mw.CreateFormFile("file", "helper.zip")
		fw.Write(zbuf.Bytes())
		mw.Close()
		return do("POST", "/api/agents/claude/skills/install", &body, mw.FormDataContentType(), true)
	}
	expect(upload(map[string]string{"helper/SKILL.md": "---\nname: helper\ndescription: Helps\n---\nbody"}), 200, `"name":"helper"`)
	expect(upload(map[string]string{"SKILL.md": "x", "../../evil": "x"}), 400, "ZIP_UNSAFE")
	expect(js("GET", "/api/agents/claude/skills", ""), 200, "Helps")
	expect(js("GET", "/api/agents/claude/skills/user/helper", ""), 200, "body")
	folder, _ := json.Marshal(map[string]string{"scope": "user", "folder": root})
	expect(js("POST", "/api/agents/claude/skills/install", string(folder)), 403, "PATH_OUTSIDE")
	expect(js("PUT", "/api/agents/claude/skills/user/helper", `{"content":"---\nname: helper\ndescription: Changed\n---\nbody"}`), 204, "")
	expect(js("GET", "/api/agents/claude/skills", ""), 200, "Changed")
	expect(js("PUT", "/api/agents/claude/skills/user/helper", `{"content":"nothing"}`), 400, "SKILL_NO_DESCRIPTION")
	expect(js("POST", "/api/agents/claude/skills/creator", `{"project":""}`), 200, "skill-creator")
	expect(js("DELETE", "/api/agents/claude/skills/user/helper", ""), 204, "")
	expect(js("DELETE", "/api/agents/claude/skills/user/helper", ""), 404, "NOT_FOUND")

	// Mods and hooks are Claude's.
	expect(js("GET", "/api/agents/claude/mods", ""), 200, `"mods":[]`)
	expect(js("GET", "/api/agents/codex/mods", ""), 404, "NOT_FOUND")
	expect(js("PUT", "/api/agents/claude/mods/x@y", `{"enabled":true}`), 404, "MOD_NOT_FOUND")
	expect(js("GET", "/api/agents/claude/hooks", ""), 200, `"present":false`)

	// Code Mode.
	expect(js("GET", "/api/codemode", ""), 200, `"enabled":false`)
	expect(js("PUT", "/api/codemode", `{"enabled":true}`), 200, `"generalSet":true`)
	expect(js("PUT", "/api/codemode", `{"enabled":false,"sessionId":"abc-1"}`), 200, `"session":false`)
	expect(js("GET", "/api/codemode?sessionId=abc-1", ""), 200, `"enabled":false`)
	expect(js("PUT", "/api/codemode", `{}`), 400, "INVALID_CODE_MODE")
	expect(js("PUT", "/api/codemode", `{"enabled":true,"sessionId":"../x"}`), 400, "INVALID")

	// From another site, a change is refused before it reaches the block.
	req := httptest.NewRequest("PUT", "/api/codemode", strings.NewReader(`{"enabled":true}`))
	req.Host = "127.0.0.1:3094"
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 403 {
		t.Fatalf("cross-site: %d", rr.Code)
	}
}

// Every route that reads or writes the CLIs' configuration is refused
// through the tunnel; Code Mode, GodCLI's own choice, is not.
func TestAgentConfigThroughTunnel(t *testing.T) {
	for _, p := range []string{"/api/agents/claude/accounts", "/api/agents/codex/mcp", "/api/agents/claude/skills/install", "/API/Agents/claude/mods/x@y", "/api/agents/claude/permissions"} {
		if !isUnder(cleanPath(p), internalPaths) {
			t.Errorf("%s reachable through the tunnel", p)
		}
	}
	if isUnder(cleanPath("/api/codemode"), internalPaths) {
		t.Error("Code Mode refused through the tunnel")
	}
}
