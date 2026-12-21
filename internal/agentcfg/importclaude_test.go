package agentcfg

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readImported(p string) string { b, _ := os.ReadFile(p); return string(b) }

func TestClaudeImport(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	work, err := f.s.AddAccount("claude", "work")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetActive(ctx, "claude", "work"); err != nil {
		t.Fatal(err)
	}
	def := filepath.Join(f.home, ".claude")
	writeFile(t, filepath.Join(def, "CLAUDE.md"), "Rispondi in italiano.\n")
	writeFile(t, filepath.Join(def, "projects", "D--shop", "memory", "MEMORY.md"), "- [Stack](stack.md)\n- [Deploy](deploy.md)\n")
	writeFile(t, filepath.Join(def, "projects", "D--shop", "memory", "stack.md"), "Go\n")
	writeFile(t, filepath.Join(def, "projects", "D--shop", "memory", "deploy.md"), "Fly\n")
	writeFile(t, filepath.Join(def, "projects", "D--blog", "memory", "style.md"), "short\n")
	writeFile(t, filepath.Join(def, "projects", "D--blog", "abc.jsonl"), "{}\n") // conversations are not part of it
	writeFile(t, filepath.Join(def, "agents", "reviewer.md"), "review\n")
	writeFile(t, filepath.Join(def, "skills", "pdf", "SKILL.md"), "pdf\n")
	// What the active account already has.
	writeFile(t, filepath.Join(work.Dir, "CLAUDE.md"), "Mine.\n")
	writeFile(t, filepath.Join(work.Dir, "projects", "D--shop", "memory", "MEMORY.md"), "- [Stack](stack.md)\n")
	writeFile(t, filepath.Join(work.Dir, "projects", "D--shop", "memory", "stack.md"), "Go and Solid\n")
	writeFile(t, filepath.Join(work.Dir, "agents", "reviewer.md"), "my reviewer\n")

	to, sources := f.s.ClaudeImportSources(ctx)
	if to != work.Dir || len(sources) != 1 || sources[0].Dir != def {
		t.Fatalf("sources: %s %+v", to, sources)
	}
	got := map[string]ClaudeImportCount{}
	for _, c := range sources[0].Categories {
		got[c.ID] = c
	}
	if c := got["memories"]; c.Found != 4 || c.Projects != 2 || c.New != 4 {
		t.Fatalf("memories preview %+v", c)
	}
	if c := got["instructions"]; c.Found != 1 || c.New != 1 {
		t.Fatalf("instructions preview %+v", c)
	}
	if c := got["agents"]; c.Found != 1 || c.New != 0 {
		t.Fatalf("agents preview %+v", c)
	}
	if _, err := os.Stat(filepath.Join(work.Dir, "projects", "D--blog")); err == nil {
		t.Fatal("a preview wrote files")
	}

	if _, err := f.s.ClaudeImport(ctx, def, nil, true); err != nil {
		t.Fatal(err)
	}
	mem := filepath.Join(work.Dir, "projects", "D--shop", "memory")
	if readImported(filepath.Join(mem, "stack.md")) != "Go and Solid\n" || readImported(filepath.Join(mem, "stack (importato).md")) != "Go\n" {
		t.Fatal("a different note must stay, the imported one beside it")
	}
	if readImported(filepath.Join(mem, "deploy.md")) != "Fly\n" {
		t.Fatal("missing note not copied")
	}
	if idx := readImported(filepath.Join(mem, "MEMORY.md")); idx != "- [Stack](stack.md)\n- [Deploy](deploy.md)\n" {
		t.Fatalf("index %q", idx)
	}
	if readImported(filepath.Join(work.Dir, "projects", "D--blog", "memory", "style.md")) != "short\n" {
		t.Fatal("second project's memory not copied")
	}
	if _, err := os.Stat(filepath.Join(work.Dir, "projects", "D--blog", "abc.jsonl")); err == nil {
		t.Fatal("a conversation was copied")
	}
	if c := readImported(filepath.Join(work.Dir, "CLAUDE.md")); !strings.HasPrefix(c, "Mine.") || !strings.Contains(c, "Rispondi in italiano.") {
		t.Fatalf("CLAUDE.md %q", c)
	}
	if readImported(filepath.Join(work.Dir, "agents", "reviewer.md")) != "my reviewer\n" || readImported(filepath.Join(work.Dir, "skills", "pdf", "SKILL.md")) != "pdf\n" {
		t.Fatal("agents kept / skills copied")
	}
	// A second import finds nothing new.
	again, _ := f.s.ClaudeImport(ctx, def, nil, false)
	for _, c := range again.Categories {
		if c.New != 0 {
			t.Fatalf("second preview: %+v", c)
		}
	}
	if _, err := f.s.ClaudeImport(ctx, work.Dir, nil, true); err != ErrSameAccount {
		t.Fatalf("same account: %v", err)
	}
	if _, err := f.s.ClaudeImport(ctx, filepath.Join(f.home, "x"), nil, true); err != ErrUnknownAccount {
		t.Fatalf("unknown: %v", err)
	}
}

func TestClaudeImportSkipsAnImportedInstructionFile(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	work, _ := f.s.AddAccount("claude", "work")
	_ = f.s.SetActive(ctx, "claude", "work")
	writeFile(t, filepath.Join(f.home, ".claude", "CLAUDE.md"), "Global rules\n")
	writeFile(t, filepath.Join(work.Dir, "CLAUDE.md"), "@"+filepath.Join(f.home, ".claude", "CLAUDE.md")+"\n")
	r, _ := f.s.ClaudeImport(ctx, filepath.Join(f.home, ".claude"), []string{"instructions"}, false)
	if r.Categories[0].New != 0 {
		t.Fatalf("an @ import already brings it: %+v", r.Categories[0])
	}
}
