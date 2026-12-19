package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/worktrees"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestWorktreeRoutes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	ctx := context.Background()

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := auth.New(db)
	u, err := svc.Register(ctx, "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := svc.OpenSession(ctx, u.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	cat := catalog.New(db, catalog.Roots{ClaudeProjects: empty, CodexSessions: empty})
	repo := filepath.Join(t.TempDir(), "app")
	os.Mkdir(repo, 0o755)
	gitIn(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "first")
	if _, err := cat.AddProject(ctx, repo); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	(&worktreeRoutes{auth: a, cat: cat, svc: worktrees.New(gitcli.Find())}).register(mux)
	h := secure(sameOrigin(mux))
	c := &http.Cookie{Name: SessionCookie, Value: tok}
	const local = "127.0.0.1:5000"
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	decode := func(t *testing.T, b []byte) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return m
	}

	if rec := call(h, nil, "GET", "/api/worktrees?project="+url.QueryEscape(repo), "", local); rec.Code != 401 {
		t.Fatalf("without a session: %d", rec.Code)
	}
	if rec := call(h, c, "GET", "/api/worktrees?project="+url.QueryEscape(t.TempDir()), "", local); rec.Code != 404 {
		t.Fatalf("unknown project: %d", rec.Code)
	}
	if rec := call(h, c, "POST", "/api/worktrees/create", js(map[string]string{"project": repo, "branch": "../x"}), local); rec.Code != 400 {
		t.Fatalf("bad branch: %d %s", rec.Code, rec.Body)
	}

	rec := call(h, c, "POST", "/api/worktrees/create", js(map[string]string{"project": repo, "branch": "feat/a"}), local)
	if rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	wt := decode(t, rec.Body.Bytes())["worktree"].(map[string]any)["path"].(string)
	if filepath.Base(filepath.Dir(wt)) != "app-worktrees" {
		t.Errorf("path %s", wt)
	}

	rec = call(h, c, "GET", "/api/worktrees?project="+url.QueryEscape(repo), "", local)
	if rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	l := decode(t, rec.Body.Bytes())
	list := l["worktrees"].([]any)
	if len(list) != 2 || l["baseBranch"] != "main" || list[1].(map[string]any)["linkedProject"] != true {
		t.Fatalf("list %v", l)
	}

	// A path outside the repository's worktrees is refused.
	if rec := call(h, c, "POST", "/api/worktrees/open", js(map[string]string{"project": repo, "path": empty}), local); rec.Code != 404 {
		t.Errorf("open elsewhere: %d", rec.Code)
	}
	if rec := call(h, c, "POST", "/api/worktrees/remove", js(map[string]any{"project": repo, "path": repo}), local); rec.Code != 400 {
		t.Errorf("remove main: %d %s", rec.Code, rec.Body)
	}

	os.WriteFile(filepath.Join(wt, "b.txt"), []byte("two\n"), 0o644)
	if rec := call(h, c, "POST", "/api/worktrees/merge", js(map[string]any{"project": repo, "path": wt}), local); rec.Code != 409 {
		t.Errorf("dirty merge: %d %s", rec.Code, rec.Body)
	}
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "second")
	rec = call(h, c, "POST", "/api/worktrees/merge", js(map[string]any{"project": repo, "path": wt, "squash": true, "removeAfterMerge": true}), local)
	if rec.Code != 200 {
		t.Fatalf("merge: %d %s", rec.Code, rec.Body)
	}
	m := decode(t, rec.Body.Bytes())
	if m["merge"].(map[string]any)["removedWorktree"] != true || m["archivedProject"] == "" {
		t.Errorf("merge %v", m)
	}
	ps, _ := cat.Projects(ctx)
	if len(ps) != 1 {
		t.Errorf("projects after removal: %d", len(ps))
	}

	// Remove: a second worktree, removed with its branch.
	rec = call(h, c, "POST", "/api/worktrees/create", js(map[string]string{"project": repo, "branch": "tmp", "baseBranch": "main"}), local)
	if rec.Code != 200 {
		t.Fatalf("create 2: %d %s", rec.Code, rec.Body)
	}
	wt2 := decode(t, rec.Body.Bytes())["worktree"].(map[string]any)["path"].(string)
	rec = call(h, c, "POST", "/api/worktrees/remove", js(map[string]any{"project": repo, "path": wt2, "deleteBranch": true}), local)
	if rec.Code != 200 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if r := decode(t, rec.Body.Bytes())["remove"].(map[string]any); r["branchDeleted"] != true {
		t.Errorf("remove %v", r)
	}
	if !isUnder("/api/worktrees/remove", internalPaths) {
		t.Error("remove is not local only")
	}
}
