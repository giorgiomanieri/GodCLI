package agentcfg

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRehomeTarget(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	work, err := f.s.AddAccount("claude", "work")
	if err != nil {
		t.Fatal(err)
	}
	tr := filepath.Join(f.home, ".claude", "projects", "D--proj", "s.jsonl")
	limit := `{"type":"user","message":{"content":"hi"}}` + "\n" +
		`{"type":"assistant","message":{"model":"<synthetic>"},"apiError":"usage_limit_reached","error":"rate_limit","isApiErrorMessage":true}` + "\n" +
		`{"type":"system","subtype":"x"}` + "\n"
	writeFile(t, tr, limit)

	if got := f.s.RehomeTarget(ctx, "claude", tr); got != "" {
		t.Fatalf("same active account: %q", got)
	}
	if err := f.s.SetActive(ctx, "claude", "work"); err != nil {
		t.Fatal(err)
	}
	if got := f.s.RehomeTarget(ctx, "claude", tr); got != "" {
		t.Fatalf("active account signed out: %q", got)
	}
	writeFile(t, filepath.Join(work.Dir, ".credentials.json"), `{"claudeAiOauth":{"accessToken":"tok"}}`)
	if got := f.s.RehomeTarget(ctx, "claude", tr); got != "work" {
		t.Fatalf("limit hit, active signed in: %q", got)
	}
	if got := f.s.RehomeTarget(ctx, "codex", tr); got != "" {
		t.Fatalf("codex: %q", got)
	}
	writeFile(t, tr, limit+`{"type":"user","message":{"content":"ok"}}`+"\n"+`{"type":"assistant","message":{"content":[]}}`+"\n")
	if got := f.s.RehomeTarget(ctx, "claude", tr); got != "" {
		t.Fatalf("a later answer worked: %q", got)
	}
}
