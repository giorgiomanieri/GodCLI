package envpath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergeAddsMissingDirsOnce(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	sep := string(os.PathListSeparator)
	got := merge(a, []string{b, a, strings.ToUpper(b), filepath.Join(b, "missing"), "relative"})
	parts := strings.Split(got, sep)
	if len(parts) != 2 || parts[0] != a || parts[1] != b {
		t.Fatalf("merge = %q", got)
	}
}

func TestRefreshFindsAKnownDir(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	Refresh()
	if !strings.Contains(strings.ToLower(os.Getenv("PATH")), strings.ToLower(bin)) {
		t.Fatalf("PATH lacks %s: %s", bin, os.Getenv("PATH"))
	}
}
