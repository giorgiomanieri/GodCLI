package workspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// isolate keeps the user's git configuration (global, system, hooks) out of the tests.
func isolate(t *testing.T) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = Test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func newService(t *testing.T, roots ...string) *Service {
	t.Helper()
	isolate(t)
	s := New(func(context.Context) ([]string, error) { return roots, nil })
	s.Trash = nil
	return s
}

func realRoot(t *testing.T) string {
	t.Helper()
	r, err := realPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mustWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func needGit(t *testing.T) {
	if !gitcli.Find().Available() {
		t.Skip("git not installed")
	}
}

func TestCleanRel(t *testing.T) {
	ok := map[string]string{"": "", ".": "", "a/b": "a/b", "./a//b/": "a/b", `a\b`: "a/b", "a.con/x": "a.con/x"}
	for in, want := range ok {
		if got, err := cleanRel(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"..", "../x", "a/../../x", "a/..", "/etc/passwd", `\\server\share`, "C:/Windows", "a:b", "file.txt:stream", "con", "a/NUL.txt", "COM1", "a\x00b", `..\x`, "con.d/x"} {
		if got, err := cleanRel(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func TestValidName(t *testing.T) {
	for _, n := range []string{"a.txt", ".env", "Makefile", "my file.go", "è.md"} {
		if validName(n) != nil {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", `a\b`, "a:b", "x?", "trail.", "trail ", "NUL", "con.txt", "tab\tname", strings.Repeat("x", 256)} {
		if validName(n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestRoot(t *testing.T) {
	root := realRoot(t)
	other := realRoot(t)
	s := newService(t, root, `\\server\share`)
	ctx := context.Background()
	if got, err := s.Root(ctx, root); err != nil || !samePath(got, root) {
		t.Fatalf("known root: %q %v", got, err)
	}
	if runtime.GOOS == "windows" {
		if _, err := s.Root(ctx, strings.ToUpper(root)); err != nil {
			t.Fatalf("case: %v", err)
		}
	}
	for _, raw := range []string{"", other, "relative", `\\server\share`, "//server/share", root + "/..", root + string(filepath.Separator) + "sub"} {
		if _, err := s.Root(ctx, raw); !errors.Is(err, ErrRootNotAllowed) {
			t.Errorf("%q: %v", raw, err)
		}
	}
}

func TestResolveRefusesLinksOutside(t *testing.T) {
	root := realRoot(t)
	outside := realRoot(t)
	mustWrite(t, filepath.Join(outside, "secret.txt"), "secret")
	mustWrite(t, filepath.Join(root, "in", "ok.txt"), "ok")
	made := false
	if err := os.Symlink(outside, filepath.Join(root, "link")); err == nil {
		made = true
		if _, _, err := resolve(root, "link/secret.txt"); !errors.Is(err, ErrBadPath) {
			t.Errorf("symlink out: %v", err)
		}
		if _, _, err := resolve(root, "link/new.txt"); !errors.Is(err, ErrBadPath) {
			t.Errorf("symlink out, new file: %v", err)
		}
	}
	if os.Symlink(filepath.Join(root, "in"), filepath.Join(root, "inner")) == nil {
		if _, _, err := resolve(root, "inner/ok.txt"); err != nil {
			t.Errorf("symlink inside: %v", err)
		}
	}
	if runtime.GOOS == "windows" {
		// A junction needs no privilege on Windows.
		if exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(root, "junction"), outside).Run() == nil {
			made = true
			if _, _, err := resolve(root, "junction/secret.txt"); !errors.Is(err, ErrBadPath) {
				t.Errorf("junction out: %v", err)
			}
			s := newService(t, root)
			if _, err := s.Read(root, "junction/secret.txt"); !errors.Is(err, ErrBadPath) {
				t.Errorf("read through junction: %v", err)
			}
			if _, err := s.Delete(root, "junction", true); !errors.Is(err, ErrBadPath) {
				t.Errorf("delete junction: %v", err)
			}
			if _, err := os.Stat(filepath.Join(outside, "secret.txt")); err != nil {
				t.Fatal("the target was touched")
			}
		}
	}
	if !made {
		t.Skip("no link could be made here")
	}
}

func TestListReadWrite(t *testing.T) {
	needGit(t)
	root := realRoot(t)
	s := newService(t, root)
	git(t, root, "init", "-q")
	mustWrite(t, filepath.Join(root, ".gitignore"), "build/\n*.log\n")
	mustWrite(t, filepath.Join(root, "b.txt"), "b")
	mustWrite(t, filepath.Join(root, "A.txt"), "a")
	mustWrite(t, filepath.Join(root, "x.log"), "log")
	mustWrite(t, filepath.Join(root, "build", "out.js"), "x")
	mustWrite(t, filepath.Join(root, "src", "main.go"), "package main\n")
	l, err := s.List(context.Background(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	flags := map[string]Entry{}
	for _, e := range l.Entries {
		names = append(names, e.Name)
		flags[e.Name] = e
	}
	if got := strings.Join(names, ","); got != "build,src,.gitignore,A.txt,b.txt,x.log" {
		t.Fatalf("order: %s", got)
	}
	if !flags["build"].Ignored || !flags["x.log"].Ignored || flags["A.txt"].Ignored || !flags[".gitignore"].Hidden {
		t.Fatalf("flags: %+v", flags)
	}
	if _, err := s.List(context.Background(), root, "A.txt"); !errors.Is(err, ErrNotDir) {
		t.Fatalf("list a file: %v", err)
	}
	if _, err := s.List(context.Background(), root, "../"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("list up: %v", err)
	}

	// CRLF and a BOM survive an edit.
	mustWrite(t, filepath.Join(root, "win.txt"), "\xEF\xBB\xBFone\r\ntwo\r\n")
	f, err := s.Read(root, "win.txt")
	if err != nil || f.Kind != "text" || f.Eol != "crlf" || !f.Bom || f.Content != "one\ntwo\n" {
		t.Fatalf("read: %+v %v", f, err)
	}
	saved, err := s.Write(root, "win.txt", Save{Content: "one\ntwo\nthree\n", BaseHash: f.Hash, Eol: f.Eol, Bom: f.Bom})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "win.txt")); string(b) != "\xEF\xBB\xBFone\r\ntwo\r\nthree\r\n" {
		t.Fatalf("on disk: %q", b)
	}
	// The old hash no longer matches: conflict, unless forced.
	if _, err := s.Write(root, "win.txt", Save{Content: "x", BaseHash: f.Hash}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale hash: %v", err)
	}
	if _, err := s.Write(root, "win.txt", Save{Content: "x"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("no hash: %v", err)
	}
	if _, err := s.Write(root, "win.txt", Save{Content: "y", BaseHash: saved.Hash}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(root, "win.txt", Save{Content: "forced", Force: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(root, "missing.txt", Save{Content: "x", Force: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("write missing: %v", err)
	}
	if _, err := s.Write(root, "src", Save{Content: "x", Force: true}); !errors.Is(err, ErrIsDir) {
		t.Fatalf("write folder: %v", err)
	}

	os.WriteFile(filepath.Join(root, "bin.dat"), []byte{1, 2, 0, 3}, 0o644)
	if f, _ := s.Read(root, "bin.dat"); f.Kind != "binary" || f.Content != "" {
		t.Fatalf("binary: %+v", f)
	}
	os.WriteFile(filepath.Join(root, "big.txt"), bytes.Repeat([]byte("a"), MaxText+1), 0o644)
	if f, _ := s.Read(root, "big.txt"); f.Kind != "large" || f.Content != "" {
		t.Fatalf("large: %+v", f.Kind)
	}
	os.WriteFile(filepath.Join(root, "pic.PNG"), []byte("\x89PNG"), 0o644)
	if f, _ := s.Read(root, "pic.PNG"); f.Kind != "image" {
		t.Fatalf("image: %+v", f.Kind)
	}
	if _, err := s.Read(root, ""); !errors.Is(err, ErrIsDir) {
		t.Fatalf("read root: %v", err)
	}
}

func TestCreateRenameDeleteUpload(t *testing.T) {
	root := realRoot(t)
	s := newService(t, root)
	if _, err := s.Create(root, "docs", true); err != nil {
		t.Fatal(err)
	}
	e, err := s.Create(root, "docs/a.md", false)
	if err != nil || e.Path != "docs/a.md" || e.Kind != "file" {
		t.Fatalf("create: %+v %v", e, err)
	}
	if _, err := s.Create(root, "docs/a.md", false); !errors.Is(err, ErrExists) {
		t.Fatalf("again: %v", err)
	}
	for _, bad := range []string{"docs/a?.md", "docs/NUL", "", "docs/trail."} {
		if _, err := s.Create(root, bad, false); err == nil {
			t.Fatalf("%q created", bad)
		}
	}
	if _, err := s.Create(root, "nope/x.md", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no parent: %v", err)
	}
	if _, err := s.Create(root, "../escape.txt", false); !errors.Is(err, ErrBadPath) {
		t.Fatalf("escape: %v", err)
	}

	if e, err := s.Rename(root, "docs/a.md", "docs/b.md"); err != nil || e.Name != "b.md" {
		t.Fatalf("rename: %+v %v", e, err)
	}
	if e, err := s.Rename(root, "docs/b.md", "docs/B.md"); err != nil || e.Name != "B.md" {
		t.Fatalf("case only: %+v %v", e, err)
	}
	s.Create(root, "docs/c.md", false)
	if _, err := s.Rename(root, "docs/c.md", "docs/B.md"); !errors.Is(err, ErrExists) {
		t.Fatalf("over another: %v", err)
	}
	if _, err := s.Rename(root, "docs", "docs/inner"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("into itself: %v", err)
	}
	if _, err := s.Rename(root, "docs/c.md", "../c.md"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("out: %v", err)
	}
	if _, err := s.Rename(root, "", "x"); !errors.Is(err, ErrBadName) {
		t.Fatalf("root: %v", err)
	}

	// No Recycle Bin: the client must ask for a permanent delete.
	if _, err := s.Delete(root, "docs/c.md", false); !errors.Is(err, ErrNoTrash) {
		t.Fatalf("no trash: %v", err)
	}
	var trashed []string
	s.Trash = func(p string) error { trashed = append(trashed, p); return os.Remove(p) }
	if ok, err := s.Delete(root, "docs/c.md", false); err != nil || !ok || len(trashed) != 1 {
		t.Fatalf("trash: %v %v", ok, err)
	}
	if _, err := s.Delete(root, "", true); !errors.Is(err, ErrBadPath) {
		t.Fatalf("root deleted: %v", err)
	}
	if _, err := s.Delete(root, ".", true); !errors.Is(err, ErrBadPath) {
		t.Fatalf("root deleted: %v", err)
	}
	if _, err := s.Delete(root, "gone.txt", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if ok, err := s.Delete(root, "docs", true); err != nil || ok {
		t.Fatalf("permanent: %v %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); !os.IsNotExist(err) {
		t.Fatal("still there")
	}

	e, err = s.Upload(root, "", `..\..\evil.txt`, strings.NewReader("hi"), false)
	if err != nil || e.Path != "evil.txt" {
		t.Fatalf("upload keeps only the name: %+v %v", e, err)
	}
	if _, err := s.Upload(root, "", "evil.txt", strings.NewReader("again"), false); !errors.Is(err, ErrExists) {
		t.Fatalf("no overwrite: %v", err)
	}
	if _, err := s.Upload(root, "", "evil.txt", strings.NewReader("again"), true); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "evil.txt")); string(b) != "again" {
		t.Fatalf("content %q", b)
	}
	if _, err := s.Upload(root, "../", "x.txt", strings.NewReader("x"), false); !errors.Is(err, ErrBadPath) {
		t.Fatalf("upload out: %v", err)
	}
	if _, err := s.Upload(root, "", "CON", strings.NewReader("x"), false); !errors.Is(err, ErrBadName) {
		t.Fatalf("device name: %v", err)
	}
	if _, err := s.Upload(root, "evil.txt", "x.txt", strings.NewReader("x"), false); !errors.Is(err, ErrNotDir) {
		t.Fatalf("into a file: %v", err)
	}
	left, _ := os.ReadDir(root)
	for _, d := range left {
		if strings.HasPrefix(d.Name(), ".godcli") {
			t.Fatalf("temporary file left: %s", d.Name())
		}
	}
}

func TestTrashForReal(t *testing.T) {
	if os.Getenv("GODCLI_TEST_TRASH") != "1" {
		t.Skip("moves a file to the real Recycle Bin: set GODCLI_TEST_TRASH=1")
	}
	fn := trashFunc()
	if fn == nil {
		t.Skip("no Recycle Bin here")
	}
	p := filepath.Join(realRoot(t), "godcli-trash-test.txt")
	mustWrite(t, p, "x")
	if err := fn(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("still there")
	}
}

func TestFilesAndSearch(t *testing.T) {
	needGit(t)
	root := realRoot(t)
	s := newService(t, root)
	s.Ripgrep = ""
	mustWrite(t, filepath.Join(root, "node_modules", "dep", "index.js"), "needle")
	mustWrite(t, filepath.Join(root, "src", "a.go"), "package a\n// Needle here\nfunc x() {}\n")
	mustWrite(t, filepath.Join(root, "README.md"), "no match\nneedle at end")
	os.WriteFile(filepath.Join(root, "blob.bin"), []byte("needle\x00\x01"), 0o644)
	ctx := context.Background()

	// Not a repository: the walk skips node_modules.
	l, err := s.Files(ctx, root)
	if err != nil || strings.Join(l.Files, ",") != "README.md,blob.bin,src/a.go" {
		t.Fatalf("walk: %v %v", l.Files, err)
	}
	git(t, root, "init", "-q")
	mustWrite(t, filepath.Join(root, ".gitignore"), "node_modules/\n*.bin\n")
	l, err = s.Files(ctx, root)
	if err != nil || strings.Join(l.Files, ",") != ".gitignore,README.md,src/a.go" {
		t.Fatalf("git: %v %v", l.Files, err)
	}

	r, err := s.Search(ctx, root, Query{Text: "needle"})
	if err != nil || r.Engine != "go" || len(r.Results) != 2 {
		t.Fatalf("search: %+v %v", r, err)
	}
	if m := r.Results[1]; m.Path != "src/a.go" || m.Line != 2 || m.Col != 4 || m.Text != "// Needle here" {
		t.Fatalf("match: %+v", m)
	}
	if r, _ := s.Search(ctx, root, Query{Text: "Needle", CaseSensitive: true}); len(r.Results) != 1 {
		t.Fatalf("case: %+v", r)
	}
	if r, _ := s.Search(ctx, root, Query{Text: "func \\w+\\(", Regex: true}); len(r.Results) != 1 {
		t.Fatalf("regex: %+v", r)
	}
	if r, _ := s.Search(ctx, root, Query{Text: "x()"}); len(r.Results) != 1 {
		t.Fatalf("literal: %+v", r)
	}
	for _, bad := range []Query{{Text: ""}, {Text: "   "}, {Text: "(", Regex: true}, {Text: strings.Repeat("a", 501)}} {
		if _, err := s.Search(ctx, root, bad); !errors.Is(err, ErrBadName) {
			t.Fatalf("%q: %v", bad.Text, err)
		}
	}
	if rg, err := exec.LookPath("rg"); err == nil {
		s.Ripgrep = rg
		r, err := s.Search(ctx, root, Query{Text: "needle"})
		if err != nil || r.Engine != "rg" || len(r.Results) != 2 || r.Results[1].Path != "src/a.go" {
			t.Fatalf("rg: %+v %v", r, err)
		}
	}
}

func TestGitFlow(t *testing.T) {
	needGit(t)
	top := realRoot(t)
	ctx := context.Background()
	// The project is a subfolder of the repository.
	root := filepath.Join(top, "app")
	mustWrite(t, filepath.Join(root, "keep.txt"), "one\n")
	mustWrite(t, filepath.Join(top, "outside.txt"), "x\n")
	s := newService(t, root)

	st, err := s.Status(ctx, root)
	if err != nil || st.Repo {
		t.Fatalf("not a repo yet: %+v %v", st, err)
	}
	if _, err := s.Log(ctx, root, 0, 10); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("log outside a repo: %v", err)
	}
	git(t, top, "init", "-q")
	st, _ = s.Status(ctx, root)
	if !st.Repo || st.HasHead || len(st.Files) != 1 || st.Files[0].Path != "keep.txt" || st.Files[0].Kind != "untracked" {
		t.Fatalf("fresh: %+v", st)
	}
	if err := s.Stage(ctx, root, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Unstage(ctx, root, []string{"keep.txt"}, false); err != nil {
		t.Fatalf("unstage without HEAD: %v", err)
	}
	s.Stage(ctx, root, []string{"keep.txt"}, false)
	if _, err := s.Commit(ctx, root, "  "); !errors.Is(err, ErrBadMessage) {
		t.Fatalf("empty message: %v", err)
	}
	hash, err := s.Commit(ctx, root, "first\n\nbody")
	if err != nil || hash == "" {
		t.Fatalf("commit: %q %v", hash, err)
	}
	// Only the project folder's changes are listed and staged.
	st, _ = s.Status(ctx, root)
	if !st.HasHead || st.Branch != "main" || len(st.Files) != 0 {
		t.Fatalf("after commit: %+v", st)
	}

	mustWrite(t, filepath.Join(root, "keep.txt"), "one\ntwo\n")
	mustWrite(t, filepath.Join(root, "new.txt"), "fresh\n")
	st, _ = s.Status(ctx, root)
	kinds := map[string]string{}
	for _, f := range st.Files {
		kinds[f.Path] = f.Kind
	}
	if kinds["keep.txt"] != "modified" || kinds["new.txt"] != "untracked" || len(kinds) != 2 {
		t.Fatalf("changes: %+v", st.Files)
	}
	d, err := s.FileDiff(ctx, root, "keep.txt", false, false)
	if err != nil || !strings.Contains(d.Diff, "+two") {
		t.Fatalf("diff: %+v %v", d, err)
	}
	d, err = s.FileDiff(ctx, root, "new.txt", false, true)
	if err != nil || !strings.Contains(d.Diff, "+fresh") {
		t.Fatalf("untracked diff: %+v %v", d, err)
	}
	if _, err := s.FileDiff(ctx, root, "../outside.txt", false, false); !errors.Is(err, ErrBadPath) {
		t.Fatalf("diff outside: %v", err)
	}
	s.Stage(ctx, root, []string{"keep.txt"}, false)
	if d, _ := s.FileDiff(ctx, root, "keep.txt", true, false); !strings.Contains(d.Diff, "+two") {
		t.Fatalf("staged diff: %+v", d)
	}
	if err := s.Stage(ctx, root, []string{"../outside.txt"}, false); !errors.Is(err, ErrBadPath) {
		t.Fatalf("stage outside: %v", err)
	}
	if err := s.Discard(ctx, root, []string{"keep.txt", "new.txt"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "keep.txt")); string(b) != "one\n" {
		t.Fatalf("discarded: %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("new file kept")
	}
	if b, _ := os.ReadFile(filepath.Join(top, "outside.txt")); string(b) != "x\n" {
		t.Fatal("a file outside the project changed")
	}

	// A rename, staged.
	git(t, root, "mv", "keep.txt", "kept.txt")
	st, _ = s.Status(ctx, root)
	if len(st.Files) != 1 || st.Files[0].Kind != "renamed" || st.Files[0].Path != "kept.txt" || st.Files[0].Orig != "keep.txt" {
		t.Fatalf("rename: %+v", st.Files)
	}
	if err := s.Discard(ctx, root, []string{"kept.txt"}); err != nil {
		t.Fatal(err)
	}
	if st, _ = s.Status(ctx, root); len(st.Files) != 0 {
		t.Fatalf("rename discarded: %+v", st.Files)
	}

	for i := 0; i < 3; i++ {
		mustWrite(t, filepath.Join(root, "keep.txt"), strings.Repeat("x", i+2))
		s.Stage(ctx, root, nil, true)
		s.Commit(ctx, root, "change "+string(rune('a'+i)))
	}
	h, err := s.Log(ctx, root, 0, 2)
	if err != nil || len(h.Commits) != 2 || !h.More || h.Commits[0].Subject != "change c" {
		t.Fatalf("log: %+v %v", h, err)
	}
	h, _ = s.Log(ctx, root, 2, 2)
	if len(h.Commits) != 2 || h.More || h.Commits[1].Subject != "first" {
		t.Fatalf("page 2: %+v", h)
	}
	c, err := s.Show(ctx, root, h.Commits[1].Hash)
	if err != nil || c.Body != "body" || !strings.Contains(c.Diff, "+one") {
		t.Fatalf("show: %+v %v", c, err)
	}
	for _, bad := range []string{"", "HEAD", "--all", "abc", "zzzzzzz"} {
		if _, err := s.Show(ctx, root, bad); !errors.Is(err, ErrBadRef) {
			t.Fatalf("show %q: %v", bad, err)
		}
	}

	// Branches.
	if err := s.CreateBranch(ctx, root, "feature/x", ""); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"-f", "a b", "a..b", "", "x~1"} {
		if err := s.CreateBranch(ctx, root, bad, ""); !errors.Is(err, ErrBadRef) {
			t.Fatalf("branch %q: %v", bad, err)
		}
	}
	mustWrite(t, filepath.Join(root, "f.txt"), "f")
	s.Stage(ctx, root, nil, true)
	s.Commit(ctx, root, "on feature")
	if err := s.Checkout(ctx, root, "main", false); err != nil {
		t.Fatal(err)
	}
	bs, err := s.Branches(ctx, root)
	if err != nil || len(bs) != 2 {
		t.Fatalf("branches: %+v %v", bs, err)
	}
	var ge *gitcli.Error
	if err := s.DeleteBranch(ctx, root, "feature/x"); !errors.As(err, &ge) || !strings.Contains(ge.Message, "not fully merged") {
		t.Fatalf("unmerged deleted: %v", err)
	}
	s.CreateBranch(ctx, root, "merged", "")
	s.Checkout(ctx, root, "main", false)
	bs, _ = s.Branches(ctx, root)
	for _, b := range bs {
		if b.Name == "merged" && !b.Merged || b.Name == "feature/x" && b.Merged || b.Name == "main" && !b.Current {
			t.Fatalf("flags: %+v", bs)
		}
	}
	if err := s.DeleteBranch(ctx, root, "merged"); err != nil {
		t.Fatal(err)
	}
	if err := s.Push(ctx, root); !errors.Is(err, ErrNoRemote) {
		t.Fatalf("push without remote: %v", err)
	}

	// A local bare remote: push sets the upstream, pull is fast-forward only.
	bare := realRoot(t)
	git(t, bare, "init", "-q", "--bare")
	git(t, top, "remote", "add", "origin", bare)
	if err := s.Push(ctx, root); err != nil {
		t.Fatal(err)
	}
	st, _ = s.Status(ctx, root)
	if st.Upstream != "origin/main" || st.Ahead != 0 || st.Behind != 0 {
		t.Fatalf("after push: %+v", st)
	}
	mustWrite(t, filepath.Join(root, "keep.txt"), "ahead")
	s.Stage(ctx, root, nil, true)
	s.Commit(ctx, root, "ahead")
	if st, _ = s.Status(ctx, root); st.Ahead != 1 {
		t.Fatalf("ahead: %+v", st)
	}
	if err := s.Push(ctx, root); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(ctx, root); err != nil {
		t.Fatal(err)
	}
	if err := s.Pull(ctx, root); err != nil {
		t.Fatal(err)
	}
	if err := s.Checkout(ctx, root, "origin/main", true); err != nil {
		t.Fatalf("remote checkout of an existing local branch: %v", err)
	}
}

func TestParseStatus(t *testing.T) {
	out := "# branch.oid 0123456789abcdef\x00# branch.head dev\x00# branch.upstream origin/dev\x00# branch.ab +2 -1\x00" +
		"1 .M N... 100644 100644 100644 aaa bbb sub/with space.txt\x00" +
		"1 A. N... 000000 100644 100644 aaa bbb sub/new.go\x00" +
		"1 D. N... 100644 000000 000000 aaa bbb sub/gone.go\x00" +
		"2 R. N... 100644 100644 100644 aaa bbb R100 sub/to.go\x00sub/from.go\x00" +
		"u UU N... 100644 100644 100644 100644 a b c sub/conflict.go\x00" +
		"? sub/untracked.txt\x00"
	var st GitStatus
	parseStatus(out, "sub/", &st)
	if st.Branch != "dev" || st.Head != "0123456" || !st.HasHead || st.Upstream != "origin/dev" || st.Ahead != 2 || st.Behind != 1 {
		t.Fatalf("head: %+v", st)
	}
	want := []string{"with space.txt modified false true", "new.go added true false", "gone.go deleted true false", "to.go renamed true false", "conflict.go conflicted false true", "untracked.txt untracked false true"}
	if len(st.Files) != len(want) {
		t.Fatalf("files: %+v", st.Files)
	}
	for i, f := range st.Files {
		got := f.Path + " " + f.Kind + " " + map[bool]string{true: "true", false: "false"}[f.Staged] + " " + map[bool]string{true: "true", false: "false"}[f.Unstaged]
		if got != want[i] {
			t.Errorf("%d: %s, want %s", i, got, want[i])
		}
	}
	if st.Files[3].Orig != "from.go" {
		t.Fatalf("orig: %+v", st.Files[3])
	}
}
