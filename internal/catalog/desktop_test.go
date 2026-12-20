package catalog

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A Claude Desktop record brings its folder in as a project and its title to the session, once.
func TestImportDesktop(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	if _, err := c.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "scratch-workspaces", "x")
	os.MkdirAll(scratch, 0o755)
	dir := filepath.Join(t.TempDir(), "claude-code-sessions")
	write := func(name string, r desktopRecord) {
		p := filepath.Join(dir, "acc", "org", name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		b, _ := json.Marshal(r)
		os.WriteFile(p, b, 0o600)
	}
	write("local_a.json", desktopRecord{CliSessionID: "11111111-1111-1111-1111-111111111111", Cwd: work, Title: "Dal desktop"})
	write("local_b.json", desktopRecord{CliSessionID: "missing", Cwd: scratch, Title: "Scratch"})
	recs := readDesktopRecords([]string{dir})
	if len(recs) != 2 {
		t.Fatalf("records: %d", len(recs))
	}
	if p, ti := c.importDesktop(ctx, recs); p != 1 || ti != 1 {
		t.Fatalf("projects %d titles %d", p, ti)
	}
	s, err := c.session(ctx, "claude", "11111111-1111-1111-1111-111111111111")
	if err != nil || s.Title != "Dal desktop" {
		t.Fatalf("%+v %v", s, err)
	}
	// Once: a title the user changes afterwards stays.
	other := "Mio"
	c.SetSession(ctx, "claude", s.ID, SessionPatch{Title: &other})
	if p, ti := c.importDesktop(ctx, recs); p != 0 || ti != 0 {
		t.Fatalf("again: projects %d titles %d", p, ti)
	}
}
