package agentcfg

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/chat"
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

func TestMoveCarriesFolderTrust(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	work, err := f.s.AddAccount("claude", "work")
	if err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(f.home, "proj", "app")
	cwdJSON, _ := json.Marshal(cwd)
	tr := filepath.Join(f.home, ".claude", "projects", "proj-app", "s.jsonl")
	writeFile(t, tr, `{"type":"summary"}`+"\n"+`{"type":"user","cwd":`+string(cwdJSON)+`}`+"\n")
	parentKey := filepath.ToSlash(filepath.Join(f.home, "proj"))
	parent, _ := json.Marshal(parentKey)
	writeFile(t, f.s.Dirs.ClaudeJSON, `{"projects":{`+string(parent)+`:{"hasTrustDialogAccepted":true}}}`)
	writeFile(t, filepath.Join(work.Dir, ".claude.json"), `{"userID":"x","projects":{"other":{"hasTrustDialogAccepted":false}}}`)

	moved, err := f.s.MoveSession(ctx, "claude", tr, "work")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(work.Dir, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		UserID   string                     `json:"userID"`
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.UserID != "x" || got.Projects["other"] == nil {
		t.Fatalf("other keys lost: %s", data)
	}
	if got.Projects[parentKey] == nil {
		t.Fatalf("trust not carried: %s", data)
	}

	// A resume whose known path is stale still finds the session's account.
	l := f.s.Launch(ctx, chat.LaunchRequest{Provider: "claude", SessionID: "s", Resume: true, Transcript: tr})
	if len(l.Env) != 1 || l.Env[0] != "CLAUDE_CONFIG_DIR="+work.Dir || moved == tr {
		t.Fatalf("stale path resumed with %v", l.Env)
	}
}
