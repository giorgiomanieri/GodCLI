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
	"time"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/usage"
)

func TestUsageRoutes(t *testing.T) {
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
	home := t.TempDir()
	us := usage.New(filepath.Join(home, "claude"), filepath.Join(home, "codex"))
	us.UsageURL = "http://127.0.0.1:1/never"
	us.Getenv = func(string) string { return "" }
	os.MkdirAll(filepath.Join(home, "codex"), 0o755)
	os.WriteFile(filepath.Join(home, "codex", "auth.json"), []byte("{}"), 0o600)
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	(&usageRoutes{auth: a, svc: us}).register(mux)
	h := secure(sameOrigin(mux))

	cases := []struct {
		name, path string
		cookie     bool
		status     int
		check      func(t *testing.T, body map[string]any)
	}{
		{name: "needs a session", path: "/api/usage/claude", status: http.StatusUnauthorized},
		{name: "unknown agent", path: "/api/usage/gemini", cookie: true, status: http.StatusNotFound},
		{name: "claude without credentials", path: "/api/usage/claude?days=7&tz=UTC", cookie: true, status: http.StatusOK, check: func(t *testing.T, b map[string]any) {
			if b["limits"].(map[string]any)["status"] != "signedOut" || b["signedIn"] != false {
				t.Errorf("body %v", b)
			}
			if n := len(b["history"].(map[string]any)["daily"].([]any)); n != 7 {
				t.Errorf("days %d", n)
			}
		}},
		{name: "claude limits only", path: "/api/usage/claude?only=limits", cookie: true, status: http.StatusOK, check: func(t *testing.T, b map[string]any) {
			if b["limits"].(map[string]any)["status"] != "signedOut" || b["provider"] != "claude" {
				t.Errorf("body %v", b)
			}
			if d := b["history"].(map[string]any)["daily"]; d != nil {
				t.Errorf("history read: %v", d)
			}
		}},
		{name: "codex signed in, no data", path: "/api/usage/codex?days=500&tz=Not/AZone&tzOffset=90", cookie: true, status: http.StatusOK, check: func(t *testing.T, b map[string]any) {
			hist := b["history"].(map[string]any)
			if b["limits"].(map[string]any)["status"] != "noData" || hist["days"] != float64(usage.MaxDays) || hist["timeZone"] != "UTC+1:30" {
				t.Errorf("body %v", b)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			if c.cookie {
				req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, strings.TrimSpace(rec.Body.String()))
			}
			if c.check != nil {
				var body map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				c.check(t, body)
			}
		})
	}
}

func TestUsageZone(t *testing.T) {
	cases := []struct{ name, tz, off, want string }{
		{"named zone", "UTC", "", "UTC"},
		{"offset east", "", "120", "UTC+2:00"},
		{"offset west", "Bad/Zone", "-330", "UTC-5:30"},
		{"offset out of range", "", "100000", time.Local.String()},
	}
	for _, c := range cases {
		if got := usageZone(c.tz, c.off).String(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
