package catalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestExtraRoots(t *testing.T) {
	c, roots := emptyCatalog(t)
	claudeSession(t, roots, "D--proj", "aaaa", `D:\proj`, "2026-12-19T09:00:00.000Z", "default", "ok")
	other := Roots{ClaudeProjects: filepath.Join(t.TempDir(), "projects")}
	path := claudeSession(t, other, "D--proj", "bbbb", `D:\proj`, "2026-12-19T10:00:00.000Z", "profile", "ok")
	ctx := context.Background()
	c.Scan(ctx)
	if s, _ := c.Sessions(ctx, `D:\proj`, 10); len(s) != 1 {
		t.Fatalf("without extra roots: %d", len(s))
	}
	c.SetExtraRoots(func() []Roots { return []Roots{other} })
	c.Scan(ctx)
	if s, _ := c.Sessions(ctx, `D:\proj`, 10); len(s) != 2 {
		t.Fatalf("with extra roots: %d", len(s))
	}
	if !c.KnownFolder(ctx, `D:\proj`) || !c.KnownFolder(ctx, `D:\proj\`) || c.KnownFolder(ctx, `D:\other`) {
		t.Fatal("KnownFolder")
	}
	if err := c.Delete(ctx, "claude", "bbbb"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("transcript in the extra root not deleted")
	}
}
