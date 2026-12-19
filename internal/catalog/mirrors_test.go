package catalog

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

func TestMirrorsAreScannedAndListed(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := New(db, Roots{})
	mirrors := filepath.Join(dir, "mirrors")
	c.SetMirrors(mirrors)
	if c.MirrorPath("claude", "x") != "" || c.MirrorPath("cursor", "../x") != "" || c.MirrorPath("cursor", `a\b`) != "" {
		t.Fatal("only safe ids of mirrored providers have a mirror path")
	}
	path := c.MirrorPath("cursor", "chat-1")
	work := t.TempDir()
	h := transcript.MirrorHeader{Provider: "cursor", SessionID: "chat-1", Cwd: work, Title: "Hello", FirstTimestamp: "2026-12-19T10:00:00Z", LastTimestamp: "2026-12-19T10:01:00Z"}
	if _, err := transcript.WriteMirror(path, h, []transcript.Message{{ID: "1", Kind: transcript.KindText, Role: "user", Content: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	ss, err := c.Sessions(context.Background(), work, 10)
	if err != nil || len(ss) != 1 || ss[0].Provider != "cursor" || ss[0].Title != "Hello" {
		t.Fatalf("sessions %+v %v", ss, err)
	}
	page, err := c.Messages(context.Background(), "cursor", "chat-1", 10, 0)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("messages %+v %v", page, err)
	}
	if err := c.Delete(context.Background(), "cursor", "chat-1"); err != ErrNotFound {
		t.Fatalf("mirrored sessions are not deleted for good: %v", err)
	}
}

func TestAddProject(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := New(db, Roots{})
	ctx := context.Background()
	for _, bad := range []string{"", "relative", `\\server\share`, filepath.Join(dir, "missing")} {
		if _, err := c.AddProject(ctx, bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	work := filepath.Join(dir, "work")
	if err := mkdir(work); err != nil {
		t.Fatal(err)
	}
	p, err := c.AddProject(ctx, work)
	if err != nil || p.Path != work || p.Sessions != 0 {
		t.Fatalf("add %+v %v", p, err)
	}
	if _, err := c.AddProject(ctx, work); err != nil {
		t.Fatalf("adding twice is fine: %v", err)
	}
	ps, _ := c.Projects(ctx)
	if len(ps) != 1 || ps[0].Path != work {
		t.Fatalf("projects %+v", ps)
	}
	name := "Lavoro"
	if p, err := c.SetProject(ctx, work, ProjectPatch{Name: &name}); err != nil || p.Name != "Lavoro" {
		t.Fatalf("rename %+v %v", p, err)
	}
	yes := true
	if _, err := c.SetProject(ctx, work, ProjectPatch{Archived: &yes}); err != nil {
		t.Fatal(err)
	}
	if ps, _ := c.Projects(ctx); len(ps) != 0 {
		t.Fatalf("archived project still listed: %+v", ps)
	}
}
