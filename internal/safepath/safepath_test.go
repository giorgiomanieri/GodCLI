package safepath

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRealFollowsJunctionsAndLinks(t *testing.T) {
	base, outside := t.TempDir(), t.TempDir()
	link := filepath.Join(base, "link")
	if runtime.GOOS == "windows" {
		// A junction needs no privilege; EvalSymlinks leaves it unresolved.
		if err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).Run(); err != nil {
			t.Skip("mklink /J not available:", err)
		}
	} else if err := os.Symlink(outside, link); err != nil {
		t.Skip(err)
	}
	got, err := Real(link)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := Real(outside)
	if !strings.EqualFold(got, want) {
		t.Fatalf("Real(junction) = %q, want %q", got, want)
	}
	pre, err := RealPrefix(filepath.Join(link, "new", "file.txt"))
	if err != nil || !strings.EqualFold(pre, filepath.Join(want, "new", "file.txt")) {
		t.Fatalf("RealPrefix = %q, %v", pre, err)
	}
}

func TestRealPrefixOfMissingRoot(t *testing.T) {
	if _, rest := Existing(filepath.Join(t.TempDir(), "a", "b")); len(rest) != 2 {
		t.Fatalf("rest = %v", rest)
	}
}
