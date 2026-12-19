package catalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (*Catalog, Roots) {
	t.Helper()
	root := t.TempDir()
	roots := Roots{ClaudeProjects: filepath.Join(root, "claude", "projects"), CodexSessions: filepath.Join(root, "codex", "sessions")}
	copyFile(t, "../transcript/testdata/claude/11111111-1111-1111-1111-111111111111.jsonl",
		filepath.Join(roots.ClaudeProjects, "C--work-demo", "11111111-1111-1111-1111-111111111111.jsonl"))
	copyFile(t, "../transcript/testdata/codex/rollout-2026-12-19T11-00-00-019b2a10-aaaa-7bbb-8ccc-0123456789ab.jsonl",
		filepath.Join(roots.CodexSessions, "2026", "12", "19", "rollout-2026-12-19T11-00-00-019b2a10-aaaa-7bbb-8ccc-0123456789ab.jsonl"))
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db, roots), roots
}

func TestScanListsProjectsAndSessions(t *testing.T) {
	ctx := context.Background()
	c, _ := setup(t)
	n, err := c.Scan(ctx)
	if err != nil || n != 2 {
		t.Fatalf("first scan read %d transcripts: %v", n, err)
	}
	if n, _ := c.Scan(ctx); n != 0 {
		t.Fatalf("second scan read %d unchanged transcripts", n)
	}
	projects, err := c.Projects(ctx)
	if err != nil || len(projects) == 0 {
		t.Fatalf("projects: %v %v", projects, err)
	}
	total := 0
	for _, p := range projects {
		sessions, err := c.Sessions(ctx, p.Path, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sessions {
			total++
			page, err := c.Messages(ctx, s.Provider, s.ID, 10, 0)
			if err != nil || len(page.Messages) == 0 {
				t.Fatalf("messages of %s/%s: %d %v", s.Provider, s.ID, len(page.Messages), err)
			}
		}
	}
	if total != 2 {
		t.Fatalf("sessions listed: %d", total)
	}
}

func TestChangedAndRemovedFiles(t *testing.T) {
	ctx := context.Background()
	c, roots := setup(t)
	c.Scan(ctx)
	path := filepath.Join(roots.ClaudeProjects, "C--work-demo", "11111111-1111-1111-1111-111111111111.jsonl")
	later := time.Now().Add(time.Hour)
	os.Chtimes(path, later, later)
	if n, _ := c.Scan(ctx); n != 1 {
		t.Fatalf("touched file read %d times", n)
	}
	os.Remove(path)
	c.Scan(ctx)
	var count int
	c.db.QueryRow("SELECT COUNT(*) FROM transcripts").Scan(&count)
	if count != 1 {
		t.Fatalf("removed file still indexed: %d rows", count)
	}
}

func TestIndexCacheIsBounded(t *testing.T) {
	ctx := context.Background()
	c, _ := setup(t)
	c.MaxIndexes = 1
	c.Scan(ctx)
	projects, _ := c.Projects(ctx)
	for _, p := range projects {
		sessions, _ := c.Sessions(ctx, p.Path, 0)
		for _, s := range sessions {
			c.Messages(ctx, s.Provider, s.ID, 5, 0)
		}
	}
	if c.idxLRU.Len() != 1 {
		t.Fatalf("index cache holds %d entries", c.idxLRU.Len())
	}
}
