package projshare

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(p string) string { b, _ := os.ReadFile(p); return string(b) }

func TestMemoryTravelsWithTheProject(t *testing.T) {
	ctx := context.Background()
	a, b := newMachine(t, "pc-a"), newMachine(t, "pc-b")
	a.newSession(t, idA, "hello")
	memA := filepath.Join(a.claude, nonAlnum.ReplaceAllString(a.project, "-"), "memory")
	write(t, filepath.Join(memA, "MEMORY.md"), "- [Stack](stack.md)\n")
	write(t, filepath.Join(memA, "stack.md"), "Go and Solid\n")
	if _, err := a.svc.SetEnabled(ctx, a.project, true); err != nil {
		t.Fatal(err)
	}
	cloudAll(t, a, b)
	if r := b.sync(t); r.Memory != 2 {
		t.Fatalf("B memory moved %d", r.Memory)
	}
	memB := b.svc.memoryDir(ctx, b.project)
	if read(filepath.Join(memB, "stack.md")) != "Go and Solid\n" {
		t.Fatalf("B memory: %q in %s", read(filepath.Join(memB, "stack.md")), memB)
	}
	// B changes a note and deletes the other: A follows.
	write(t, filepath.Join(memB, "stack.md"), "Go, Solid and SQLite\n")
	_ = os.Remove(filepath.Join(memB, "MEMORY.md"))
	b.sync(t)
	cloudMirror(t, b, a)
	a.sync(t)
	if read(filepath.Join(memA, "stack.md")) != "Go, Solid and SQLite\n" {
		t.Fatal("A did not get B's note")
	}
	if _, err := os.Stat(filepath.Join(memA, "MEMORY.md")); err == nil {
		t.Fatal("A kept a note B deleted")
	}
}

func TestGlobalInstructionsBothChanged(t *testing.T) {
	ctx := context.Background()
	a, b := newMachine(t, "pc-a"), newMachine(t, "pc-b")
	cloudRoot := t.TempDir()
	dirA, dirB := t.TempDir(), t.TempDir()
	a.svc.AgentDirs = func() map[string]string { return map[string]string{"claude": dirA} }
	b.svc.AgentDirs = func() map[string]string { return map[string]string{"claude": dirB} }
	write(t, filepath.Join(dirA, "CLAUDE.md"), "rules A\n")
	write(t, filepath.Join(dirA, "other.md"), "not shared\n")
	for _, m := range []*machine{a, b} {
		if err := m.svc.SetShareGlobal(ctx, false); err != nil {
			t.Fatal(err)
		}
		if err := m.svc.SetShareGlobal(ctx, true); err == nil {
			t.Fatal("share global without a cloud folder accepted")
		}
		if err := m.svc.SetCloudRoot(ctx, cloudRoot); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.svc.SetShareGlobal(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SetShareGlobal(ctx, true); err != nil {
		t.Fatal(err)
	}
	if read(filepath.Join(dirB, "CLAUDE.md")) != "rules A\n" {
		t.Fatal("B did not get A's instructions")
	}
	if _, err := os.Stat(filepath.Join(cloudRoot, ".godcli", "global", "claude", "other.md")); err == nil {
		t.Fatal("a file other than CLAUDE.md went to the cloud")
	}
	// Both change before syncing: B's goes to the cloud, A keeps both.
	write(t, filepath.Join(dirA, "CLAUDE.md"), "rules A2\n")
	write(t, filepath.Join(dirB, "CLAUDE.md"), "rules B2\n")
	if _, err := b.svc.SyncGlobal(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.SyncGlobal(ctx); err != nil {
		t.Fatal(err)
	}
	if read(filepath.Join(dirA, "CLAUDE.md")) != "rules A2\n" || read(filepath.Join(dirA, "CLAUDE (cloud).md")) != "rules B2\n" {
		t.Fatalf("A: %q / %q", read(filepath.Join(dirA, "CLAUDE.md")), read(filepath.Join(dirA, "CLAUDE (cloud).md")))
	}
}

// cloudAll copies the whole .godcli folder one way; cloudMirror also removes what the source no longer has.
func cloudAll(t *testing.T, from, to *machine) {
	t.Helper()
	copyTree(t, filepath.Join(from.project, ".godcli"), filepath.Join(to.project, ".godcli"), false)
}

func cloudMirror(t *testing.T, from, to *machine) {
	t.Helper()
	copyTree(t, filepath.Join(from.project, ".godcli"), filepath.Join(to.project, ".godcli"), true)
}

func copyTree(t *testing.T, src, dst string, mirror bool) {
	t.Helper()
	if mirror {
		_ = filepath.Walk(dst, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				rel, _ := filepath.Rel(dst, p)
				if _, err := os.Stat(filepath.Join(src, rel)); err != nil {
					_ = os.Remove(p)
				}
			}
			return nil
		})
	}
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		write(t, filepath.Join(dst, rel), read(p))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
