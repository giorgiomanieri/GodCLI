package agentcfg

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMoveSession(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	work, err := f.s.AddAccount("claude", "work")
	if err != nil {
		t.Fatal(err)
	}
	def := filepath.Join(f.home, ".claude")
	id := "11111111-1111-1111-1111-111111111111"
	tr := filepath.Join(def, "projects", "D--proj", id+".jsonl")
	writeFile(t, tr, "{}\n")
	writeFile(t, filepath.Join(def, "projects", "D--proj", id, "subagents", "agent-a.jsonl"), "{}\n")
	writeFile(t, filepath.Join(def, "file-history", id, "x@v1"), "old")
	writeFile(t, filepath.Join(def, "todos", id+"-agent-"+id+".json"), "[]")
	writeFile(t, filepath.Join(def, "todos", "other-agent-other.json"), "[]")

	if got := f.s.ProfileOf("claude", tr).Name; got != DefaultAccount {
		t.Fatalf("owner before: %s", got)
	}
	if _, err := f.s.MoveSession(ctx, "claude", tr, "nobody"); code(err) != "NOT_FOUND" {
		t.Fatalf("unknown account: %v", err)
	}
	same, err := f.s.MoveSession(ctx, "claude", tr, DefaultAccount)
	if err != nil || same != tr {
		t.Fatalf("same account: %s %v", same, err)
	}

	moved, err := f.s.MoveSession(ctx, "claude", tr, "work")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(work.Dir, "projects", "D--proj", id+".jsonl")
	if moved != want {
		t.Fatalf("moved to %s, want %s", moved, want)
	}
	if got := f.s.ProfileOf("claude", moved).Name; got != "work" {
		t.Fatalf("owner after: %s", got)
	}
	for _, p := range []string{
		want,
		filepath.Join(work.Dir, "projects", "D--proj", id, "subagents", "agent-a.jsonl"),
		filepath.Join(work.Dir, "file-history", id, "x@v1"),
		filepath.Join(work.Dir, "todos", id+"-agent-"+id+".json"),
		filepath.Join(def, "todos", "other-agent-other.json"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing %s", p)
		}
	}
	for _, p := range []string{tr, filepath.Join(def, "projects", "D--proj", id), filepath.Join(def, "file-history", id)} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("left behind %s", p)
		}
	}

	// And back, while the other folder already has a copy: refused, nothing lost.
	writeFile(t, tr, "{}\n")
	if _, err := f.s.MoveSession(ctx, "claude", moved, DefaultAccount); code(err) != "SESSION_EXISTS" {
		t.Fatalf("existing: %v", err)
	}
	os.Remove(tr)
	back, err := f.s.MoveSession(ctx, "claude", moved, DefaultAccount)
	if err != nil || back != tr {
		t.Fatalf("back: %s %v", back, err)
	}

	// Codex keeps the rollout's dated folders.
	if _, err := f.s.AddAccount("codex", "work"); err != nil {
		t.Fatal(err)
	}
	ro := filepath.Join(f.home, ".codex", "sessions", "2026", "12", "19", "rollout-x.jsonl")
	writeFile(t, ro, "{}\n")
	got, err := f.s.MoveSession(ctx, "codex", ro, "work")
	if err != nil || f.s.ProfileOf("codex", got).Name != "work" || filepath.Base(filepath.Dir(got)) != "19" {
		t.Fatalf("codex: %s %v", got, err)
	}
}
