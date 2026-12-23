package agentcfg

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillCreatorFolderSaysWhereSkillsGo(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	data := f.s.Dirs.DataDir
	dir, err := f.s.Creator(ctx, data, f.project)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dir) != CreatorDir(data) {
		t.Fatalf("folder: %s", dir)
	}
	text := readText(t, filepath.Join(dir, "CLAUDE.md"))
	for _, want := range []string{
		filepath.Join(f.home, ".claude", "skills", "<name>", "SKILL.md"),
		filepath.Join(f.home, ".codex", "skills", "<name>", "SKILL.md"),
		filepath.Join(f.project, ".claude", "skills", "<name>", "SKILL.md"),
		filepath.Join(f.project, ".agents", "skills", "<name>", "SKILL.md"),
		"AskUserQuestion",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q", want)
		}
	}
	// A folder GodCLI does not know is not named.
	other := t.TempDir()
	general, err := f.s.Creator(ctx, data, other)
	if err != nil {
		t.Fatal(err)
	}
	if general == dir || strings.Contains(readText(t, filepath.Join(general, "CLAUDE.md")), other) {
		t.Fatalf("an unknown folder: %s", general)
	}
}

func TestSaveSkill(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	md := filepath.Join(f.home, ".claude", "skills", "helper", "SKILL.md")
	writeFile(t, md, "---\nname: helper\ndescription: Helps.\n---\nold\n")
	next := "---\nname: helper\ndescription: >\n  Helps more.\n---\nnew\n"
	if err := f.s.SaveSkill(ctx, "claude", "user", "helper", "", next); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, md); got != next {
		t.Fatalf("saved: %q", got)
	}
	for content, want := range map[string]string{
		"no frontmatter":                       "SKILL_NO_DESCRIPTION",
		"---\nname: helper\n---\nbody\n":       "SKILL_NO_DESCRIPTION",
		next + strings.Repeat("x", maxSkillMD): "SKILL_TOO_LARGE",
	} {
		if got := code(f.s.SaveSkill(ctx, "claude", "user", "helper", "", content)); got != want {
			t.Errorf("%.30q: %s, want %s", content, got, want)
		}
	}
	if readText(t, md) != next {
		t.Fatal("a refused save changed the file")
	}
	// The CLI's own skills stay as they are.
	writeFile(t, filepath.Join(f.home, ".codex", "skills", ".system", "own", "SKILL.md"), "---\ndescription: x\n---\n")
	if got := code(f.s.SaveSkill(ctx, "codex", "system", "own", "", next)); got != "SKILL_READ_ONLY" {
		t.Errorf("a system skill: %s", got)
	}
	if code(f.s.SaveSkill(ctx, "claude", "user", "ghost", "", next)) == "" {
		t.Error("an unknown skill was saved")
	}
}
