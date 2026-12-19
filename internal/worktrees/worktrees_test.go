package worktrees

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// isolate keeps the user's git config out of a test and gives commits an author.
func isolate(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "Test")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "test@example.com")
	}
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repo is a repository "app" on branch main with one commit, in its own temp folder.
func repo(t *testing.T) string {
	t.Helper()
	isolate(t)
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "init", "-q", "-b", "main")
	write(t, filepath.Join(dir, "a.txt"), "one\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "first")
	return dir
}

func code(err error) string {
	if e, ok := AsError(err); ok {
		return e.Code
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

func TestValidBranch(t *testing.T) {
	for _, ok := range []string{"main", "feature/login-form", "fix_1.2"} {
		if !ValidBranch(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "-x", "/a", "a/", "a.", "a..b", "a//b", ".hidden", "a/.b", "x.lock", "a b", "a~1", "a^", "a:b", "a\\b", "@{u}"} {
		if ValidBranch(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if folderName("feature/login form") != "feature-login-form" {
		t.Error(folderName("feature/login form"))
	}
}

func TestCreateListMergeRemove(t *testing.T) {
	ctx := context.Background()
	dir := repo(t)
	s := New(gitcli.Find())

	c, err := s.Create(ctx, dir, "feature/x", "")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(filepath.Dir(dir), "app-worktrees", "feature-x")
	if !samePath(c.Path, want) || !c.CreatedBranch {
		t.Fatalf("created %+v, want %s", c, want)
	}
	if _, err := s.Create(ctx, dir, "feature/x", ""); code(err) != "BRANCH_ALREADY_CHECKED_OUT" {
		t.Errorf("twice: %v", err)
	}
	if _, err := s.Create(ctx, dir, "../evil", ""); code(err) != "INVALID_BRANCH_NAME" {
		t.Errorf("bad name: %v", err)
	}

	write(t, filepath.Join(c.Path, "b.txt"), "two\n")
	l, err := s.List(ctx, dir, c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Worktrees) != 2 || l.BaseBranch != "main" || !l.Worktrees[0].Main || !l.Worktrees[1].Current || l.Worktrees[1].Changed != 1 {
		t.Fatalf("list %+v", l)
	}
	if _, err := s.Merge(ctx, dir, c.Path, MergeOpts{}); code(err) != "WORKTREE_SOURCE_DIRTY" {
		t.Errorf("dirty merge: %v", err)
	}
	if _, err := s.Remove(ctx, dir, c.Path, false, false); code(err) != "WORKTREE_DIRTY" {
		t.Errorf("dirty remove: %v", err)
	}
	run(t, c.Path, "add", ".")
	run(t, c.Path, "commit", "-q", "-m", "second")
	l, _ = s.List(ctx, dir, "")
	if w := l.Worktrees[1]; w.Ahead != 1 || w.Behind != 0 || w.LastSubject != "second" || w.LastDate == "" {
		t.Errorf("after commit %+v", w)
	}

	if _, err := s.Merge(ctx, dir, dir, MergeOpts{}); code(err) != "WORKTREE_MERGE_MAIN" {
		t.Errorf("merge main: %v", err)
	}
	if _, err := s.Merge(ctx, dir, filepath.Join(dir, "elsewhere"), MergeOpts{}); code(err) != "WORKTREE_NOT_FOUND" {
		t.Errorf("unknown path: %v", err)
	}
	m, err := s.Merge(ctx, dir, c.Path, MergeOpts{RemoveAfter: true})
	if err != nil {
		t.Fatal(err)
	}
	if m.Branch != "feature/x" || m.Target != "main" || !m.Removed {
		t.Errorf("merged %+v", m)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Error("b.txt not merged")
	}
	if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
		t.Error("worktree folder left")
	}
	if _, err := s.Remove(ctx, dir, dir, true, false); code(err) != "WORKTREE_NOT_FOUND" && code(err) != "WORKTREE_MAIN_NOT_REMOVABLE" {
		t.Errorf("remove main: %v", err)
	}
}

func TestMergeConflictIsUndone(t *testing.T) {
	ctx := context.Background()
	dir := repo(t)
	s := New(gitcli.Find())
	c, err := s.Create(ctx, dir, "clash", "main")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(c.Path, "a.txt"), "theirs\n")
	run(t, c.Path, "commit", "-q", "-am", "theirs")
	write(t, filepath.Join(dir, "a.txt"), "ours\n")
	run(t, dir, "commit", "-q", "-am", "ours")

	_, err = s.Merge(ctx, dir, c.Path, MergeOpts{Squash: true})
	e, ok := AsError(err)
	if !ok || e.Code != "WORKTREE_MERGE_CONFLICT" || len(e.Files) != 1 || e.Files[0] != "a.txt" {
		t.Fatalf("conflict: %v %+v", err, e)
	}
	if n, _ := s.changed(ctx, dir); n != 0 {
		t.Errorf("main left dirty: %d", n)
	}
	// An existing branch is reused when created again after removal.
	if _, err := s.Remove(ctx, dir, c.Path, false, false); err != nil {
		t.Fatal(err)
	}
	again, err := s.Create(ctx, dir, "clash", "")
	if err != nil || again.CreatedBranch {
		t.Fatalf("reuse: %+v %v", again, err)
	}
	if _, err := s.Create(ctx, dir, "other", "nope"); err == nil {
		t.Error("unknown base accepted")
	}
	r, err := s.Remove(ctx, dir, again.Path, true, true)
	if err != nil || !r.BranchDeleted {
		t.Errorf("remove: %+v %v", r, err)
	}
}

func TestNotARepository(t *testing.T) {
	isolate(t)
	s := New(gitcli.Find())
	if _, err := s.List(context.Background(), t.TempDir(), ""); code(err) != "NOT_A_GIT_REPOSITORY" {
		t.Errorf("got %v", err)
	}
}
