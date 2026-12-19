package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/composer"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestComposerRoutes(t *testing.T) {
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
	root := t.TempDir()
	account, project, stranger := filepath.Join(root, "acc"), filepath.Join(root, "proj"), filepath.Join(root, "other")
	for path, text := range map[string]string{
		filepath.Join(account, "commands", "mine.md"):              "My command",
		filepath.Join(project, ".claude", "commands", "ours.md"):   "Project command",
		filepath.Join(stranger, ".claude", "commands", "their.md"): "Not a known project",
	} {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(text), 0o644)
	}
	// A running session ("live", started in the default mode) and its restarts.
	runningMode := map[string]string{"live": "", "busy": "plan"}
	var restarted []string
	a := &authRoutes{svc: svc}
	mux := http.NewServeMux()
	a.register(mux)
	(&composerRoutes{
		auth: a, modes: &composer.Store{DB: db},
		accountDir: func(context.Context, string, string) string { return account },
		known:      func(_ context.Context, p string) bool { return p == filepath.Clean(project) },
		running: func(_, id string) (string, bool) {
			m, ok := runningMode[id]
			return m, ok
		},
		restart: func(_, id string) bool {
			restarted = append(restarted, id)
			if id == "busy" {
				return true // waits for the end of the turn
			}
			delete(runningMode, id)
			return false
		},
	}).register(mux)
	h := secure(sameOrigin(mux))

	cases := []struct {
		name, method, path, body string
		status                   int
		check                    func(t *testing.T, body string)
	}{
		{name: "needs a session", method: "GET", path: "/api/composer/claude/commands", status: http.StatusUnauthorized},
		{name: "unknown agent", method: "GET", path: "/api/composer/gemini/commands", status: http.StatusNotFound},
		{name: "bad session id", method: "GET", path: "/api/composer/claude/mode?sessionId=a/b", status: http.StatusBadRequest},
		{name: "commands of a known project", method: "GET", path: "/api/composer/claude/commands?cwd=" + url.QueryEscape(project), status: http.StatusOK, check: func(t *testing.T, b string) {
			if !strings.Contains(b, `"/mine"`) || !strings.Contains(b, `"/ours"`) || !strings.Contains(b, `"/compact"`) {
				t.Errorf("body %s", b)
			}
		}},
		{name: "an unknown folder gives only the account's", method: "GET", path: "/api/composer/claude/commands?cwd=" + url.QueryEscape(stranger), status: http.StatusOK, check: func(t *testing.T, b string) {
			if strings.Contains(b, "their") || !strings.Contains(b, `"/mine"`) {
				t.Errorf("body %s", b)
			}
		}},
		{name: "new sessions start in the default mode", method: "GET", path: "/api/composer/claude/mode", status: http.StatusOK, check: func(t *testing.T, b string) {
			if !strings.Contains(b, `"mode":"default"`) || !strings.Contains(b, `"bypassPermissions"`) || strings.Contains(b, `"running":true`) {
				t.Errorf("body %s", b)
			}
		}},
		{name: "codex has no plan mode", method: "PUT", path: "/api/composer/codex/mode", body: `{"mode":"plan"}`, status: http.StatusBadRequest},
		{name: "needs JSON", method: "PUT", path: "/api/composer/claude/mode", body: `mode=plan`, status: http.StatusUnsupportedMediaType},
		{name: "choice for new sessions", method: "PUT", path: "/api/composer/claude/mode", body: `{"mode":"acceptEdits"}`, status: http.StatusOK, check: func(t *testing.T, b string) {
			if !strings.Contains(b, `"mode":"acceptEdits"`) || len(restarted) != 0 {
				t.Errorf("body %s, restarted %v", b, restarted)
			}
		}},
		{name: "a running session shows its mode", method: "GET", path: "/api/composer/claude/mode?sessionId=live", status: http.StatusOK, check: func(t *testing.T, b string) {
			if !strings.Contains(b, `"running":true`) || !strings.Contains(b, `"runningMode":"default"`) {
				t.Errorf("body %s", b)
			}
		}},
		{name: "same mode, no restart", method: "PUT", path: "/api/composer/claude/mode?sessionId=live", body: `{"mode":"default"}`, status: http.StatusOK, check: func(t *testing.T, b string) {
			if len(restarted) != 0 {
				t.Errorf("restarted %v", restarted)
			}
		}},
		{name: "idle session closes for the new mode", method: "PUT", path: "/api/composer/claude/mode?sessionId=live", body: `{"mode":"bypassPermissions"}`, status: http.StatusOK, check: func(t *testing.T, b string) {
			if strings.Join(restarted, ",") != "live" || strings.Contains(b, `"running":true`) || !strings.Contains(b, `"mode":"bypassPermissions"`) {
				t.Errorf("body %s, restarted %v", b, restarted)
			}
		}},
		{name: "a working session waits for its turn", method: "PUT", path: "/api/composer/claude/mode?sessionId=busy", body: `{"mode":"default"}`, status: http.StatusOK, check: func(t *testing.T, b string) {
			if !strings.Contains(b, `"restarting":true`) || !strings.Contains(b, `"runningMode":"plan"`) {
				t.Errorf("body %s", b)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var req *http.Request
			if c.body != "" {
				req = httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
				if strings.HasPrefix(c.body, "{") {
					req.Header.Set("Content-Type", "application/json")
				}
			} else {
				req = httptest.NewRequest(c.method, c.path, nil)
			}
			if c.name != "needs a session" {
				req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, strings.TrimSpace(rec.Body.String()))
			}
			if c.check != nil {
				var v any
				if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
					t.Fatal(err)
				}
				c.check(t, rec.Body.String())
			}
		})
	}
	// The mode chosen for a session is what its next start runs with.
	if m := (&composer.Store{DB: db}).StartMode(context.Background(), "claude", "live", true); m != "bypassPermissions" {
		t.Fatalf("start mode %q", m)
	}
}
