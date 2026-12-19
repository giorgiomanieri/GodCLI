package workspace

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Nothing GodCLI writes may land in .git: a hook or the repository's config
// there is a program git runs.
func TestWritesIntoGitFolderAreRefused(t *testing.T) {
	root := realRoot(t)
	s := newService(t, root)
	mustWrite(t, filepath.Join(root, ".git", "config"), "[core]\n")
	mustWrite(t, filepath.Join(root, "ok.txt"), "x")
	names := []string{".git/hooks/pre-commit", ".GIT/hooks/pre-commit", ".Git/config", ".git./hooks/x", ".git /x", "GIT~1/hooks/x", "sub/.git/hooks/x", ".g\u200cit/hooks/x"}
	for _, n := range names {
		if _, err := s.Create(root, n, false); !errors.Is(err, ErrGitDir) {
			t.Errorf("create %q: %v", n, err)
		}
		if _, err := s.Upload(root, filepath.ToSlash(filepath.Dir(n)), filepath.Base(n), strings.NewReader("evil"), true); !errors.Is(err, ErrGitDir) {
			t.Errorf("upload %q: %v", n, err)
		}
		if _, err := s.Rename(root, "ok.txt", n); !errors.Is(err, ErrGitDir) {
			t.Errorf("rename to %q: %v", n, err)
		}
	}
	if _, err := s.Write(root, ".git/config", Save{Content: "[core]\n\tfsmonitor = evil\n", Force: true}); !errors.Is(err, ErrGitDir) {
		t.Errorf("write .git/config: %v", err)
	}
	if _, err := s.Delete(root, ".git", true); !errors.Is(err, ErrGitDir) {
		t.Errorf("delete .git: %v", err)
	}
	if _, err := s.Rename(root, ".git", "moved"); !errors.Is(err, ErrGitDir) {
		t.Errorf("rename .git: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "hooks")); err == nil {
		t.Fatal("something was written into .git")
	}
	// Names that only look alike are normal files.
	if _, err := s.Create(root, ".gitignore", false); err != nil {
		t.Errorf(".gitignore: %v", err)
	}
	if _, err := s.Create(root, ".github", true); err != nil {
		t.Errorf(".github: %v", err)
	}
}

func TestLinkIntoGitFolderIsRefused(t *testing.T) {
	root := realRoot(t)
	s := newService(t, root)
	mustWrite(t, filepath.Join(root, ".git", "hooks", "README"), "x")
	link := filepath.Join(root, "hooks")
	if runtime.GOOS == "windows" {
		if err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(root, ".git", "hooks")).Run(); err != nil {
			t.Skip("mklink /J:", err)
		}
	} else if err := os.Symlink(filepath.Join(root, ".git", "hooks"), link); err != nil {
		t.Skip(err)
	}
	if _, err := s.Create(root, "hooks/pre-commit", false); !errors.Is(err, ErrGitDir) {
		t.Fatalf("create through a link into .git: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "hooks", "pre-commit")); err == nil {
		t.Fatal("the hook was written")
	}
}

// When the file cannot be replaced (Windows: another program holds it open),
// saving fails instead of writing it in place.
func TestFailedRenameDoesNotWriteInPlace(t *testing.T) {
	root := realRoot(t)
	s := newService(t, root)
	p := filepath.Join(root, "a.txt")
	mustWrite(t, p, "before")
	f, err := s.Read(root, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	renameFile = func(string, string) error { return &os.LinkError{Op: "rename", Err: os.ErrPermission} }
	defer func() { renameFile = os.Rename }()
	if _, err := s.Write(root, "a.txt", Save{Content: "after", BaseHash: f.Hash}); !errors.Is(err, ErrLocked) {
		t.Fatalf("write = %v, want ErrLocked", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "before" {
		t.Fatalf("file written in place: %q", b)
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".godcli-") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
}
