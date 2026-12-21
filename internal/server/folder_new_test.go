package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitBranch(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/feat/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := gitBranch(sub); got != "feat/x" {
		t.Fatalf("branch %q", got)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := gitBranch(sub); got != "" {
		t.Fatalf("detached: branch %q", got)
	}
}

func TestNewFolder(t *testing.T) {
	parent := t.TempDir()
	c := &catalogRoutes{}
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/folders", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		c.newFolder(w, req)
		return w
	}
	q := quoteJSON(parent)
	if w := post(`{"parent":` + q + `,"name":"shop"}`); w.Code != http.StatusOK {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if info, err := os.Stat(filepath.Join(parent, "shop")); err != nil || !info.IsDir() {
		t.Fatal("folder not made")
	}
	if w := post(`{"parent":` + q + `,"name":"shop"}`); w.Code != http.StatusConflict {
		t.Fatalf("exists: %d", w.Code)
	}
	for _, bad := range []string{"", "..", "a/b", "a:b", "x."} {
		if w := post(`{"parent":` + q + `,"name":` + quoteJSON(bad) + `}`); w.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", bad, w.Code)
		}
	}
	if w := post(`{"parent":"relative","name":"x"}`); w.Code != http.StatusBadRequest {
		t.Errorf("relative parent: %d", w.Code)
	}
}
