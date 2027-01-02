package agentcfg

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFolderContext(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	writeFile(t, filepath.Join(f.home, ".claude", "CLAUDE.md"), "global\n")
	writeFile(t, filepath.Join(f.project, "CLAUDE.md"), "project\n")
	c, err := f.s.FolderContext(ctx, f.project)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ContextFile{}
	for _, x := range c.Files {
		byName[x.Scope+"/"+x.Name] = x
	}
	if byName["global/CLAUDE.md"].Text != "global\n" || byName["project/CLAUDE.md"].Text != "project\n" || byName["project/AGENTS.md"].Exists {
		t.Fatalf("files: %+v", c.Files)
	}
	// AGENTS.md is offered even when missing: saving creates it.
	if err := f.s.SaveContextFile(ctx, f.project, filepath.Join(f.project, "AGENTS.md"), "codex\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SaveContextFile(ctx, f.project, filepath.Join(f.project, "main.go"), "x"); err != ErrNotContext {
		t.Fatalf("any file: %v", err)
	}
	note, err := f.s.AddMemoryNote(ctx, f.project, "../stack", "Go\n")
	if err != nil || filepath.Dir(note) != c.MemoryDir {
		t.Fatalf("note %s %v", note, err)
	}
	if idx, _ := os.ReadFile(filepath.Join(c.MemoryDir, "MEMORY.md")); !strings.Contains(string(idx), "(stack.md)") {
		t.Fatalf("index %q", idx)
	}
	att, err := f.s.AttachContextFile(ctx, f.project, "spec.pdf", strings.NewReader("%PDF"))
	if err != nil {
		t.Fatal(err)
	}
	cm, _ := os.ReadFile(filepath.Join(f.project, "CLAUDE.md"))
	if !strings.Contains(string(cm), "@.godcli/context/spec.pdf") {
		t.Fatalf("CLAUDE.md %q", cm)
	}
	if err := f.s.DeleteContextFile(ctx, f.project, att); err != nil {
		t.Fatal(err)
	}
	cm, _ = os.ReadFile(filepath.Join(f.project, "CLAUDE.md"))
	if strings.Contains(string(cm), "spec.pdf") || !strings.HasPrefix(string(cm), "project") {
		t.Fatalf("after delete %q", cm)
	}
	big, err := f.s.AttachContextFile(ctx, f.project, "log.txt", strings.NewReader(strings.Repeat("x", maxContextText+1)))
	if err != nil {
		t.Fatal(err)
	}
	cm, _ = os.ReadFile(filepath.Join(f.project, "CLAUDE.md"))
	if strings.Contains(string(cm), "@.godcli") || !strings.Contains(string(cm), ".godcli/context/log.txt") {
		t.Fatalf("a large file was imported whole: %q", cm)
	}
	if err := f.s.DeleteContextFile(ctx, f.project, big); err != nil {
		t.Fatal(err)
	}
	if cm, _ = os.ReadFile(filepath.Join(f.project, "CLAUDE.md")); strings.Contains(string(cm), "log.txt") {
		t.Fatalf("after delete %q", cm)
	}
	if err := f.s.DeleteContextFile(ctx, f.project, filepath.Join(f.project, "CLAUDE.md")); err != ErrNotContext {
		t.Fatalf("instructions must not be deleted: %v", err)
	}
}
