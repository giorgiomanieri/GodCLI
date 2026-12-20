package catalog

import (
	"context"
	"os"
	"testing"
	"time"
)

// What stayed in the trash past the cutoff goes for good; newer items, and sessions open in a
// terminal, stay. A project in the trash takes the sessions of its folder with it.
func TestPurgeTrash(t *testing.T) {
	ctx := context.Background()
	c, roots := emptyCatalog(t)
	oldS := claudeSession(t, roots, "D--proj", "old1", `D:\proj`, "2026-12-19T09:00:00.000Z", "a", "ok")
	newS := claudeSession(t, roots, "D--proj", "new1", `D:\proj`, "2026-12-19T10:00:00.000Z", "b", "ok")
	runS := claudeSession(t, roots, "D--proj", "run1", `D:\proj`, "2026-12-19T11:00:00.000Z", "c", "ok")
	keepS := claudeSession(t, roots, "D--proj", "keep", `D:\proj`, "2026-12-19T12:00:00.000Z", "d", "ok")
	projS := claudeSession(t, roots, "D--gone", "gone", `D:\gone`, "2026-12-18T11:00:00.000Z", "e", "ok")
	if _, err := c.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old1", "new1", "run1"} {
		if _, err := c.SetSession(ctx, "claude", id, SessionPatch{Archived: ptr(true)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.SetProject(ctx, `D:\gone`, ProjectPatch{Archived: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// Age everything in the trash but new1 past the 30 days.
	long := time.Now().Add(-TrashKeep - time.Hour).UnixMilli()
	if _, err := c.db.ExecContext(ctx, "UPDATE session_prefs SET archived_at = ? WHERE session_id != 'new1'", long); err != nil {
		t.Fatal(err)
	}
	if _, err := c.db.ExecContext(ctx, "UPDATE project_prefs SET archived_at = ?", long); err != nil {
		t.Fatal(err)
	}
	a, err := c.Archived(ctx)
	if err != nil || len(a.Sessions) != 3 || len(a.Projects) != 1 || a.KeepDays != 30 || a.Sessions[0].TrashedAt == 0 || a.Projects[0].TrashedAt != long {
		t.Fatalf("trash before: %+v %v", a, err)
	}
	running := func(_, id string) bool { return id == "run1" }
	out, err := c.PurgeTrash(ctx, time.Now().Add(-TrashKeep), running)
	if err != nil {
		t.Fatal(err)
	}
	if out.Sessions != 2 || out.Projects != 1 || out.Kept != 1 {
		t.Fatalf("purged %+v", out)
	}
	gone := func(p string) bool { _, err := os.Stat(p); return os.IsNotExist(err) }
	if !gone(oldS) || !gone(projS) || gone(newS) || gone(runS) || gone(keepS) {
		t.Fatalf("files: old %v proj %v new %v run %v keep %v", gone(oldS), gone(projS), gone(newS), gone(runS), gone(keepS))
	}
	a, _ = c.Archived(ctx)
	if ids(a.Sessions) != "run1,new1" || len(a.Projects) != 0 {
		t.Fatalf("trash after: %s %d", ids(a.Sessions), len(a.Projects))
	}
	// Emptying the trash by hand takes everything left, but what is still running.
	out, err = c.PurgeTrash(ctx, time.Time{}, running)
	if err != nil || out.Sessions != 1 || out.Kept != 1 || !gone(newS) || gone(keepS) {
		t.Fatalf("empty: %+v %v", out, err)
	}
}
