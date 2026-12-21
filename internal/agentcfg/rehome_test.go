package agentcfg

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
		t.Fatalf("active signed in: %q", got)
	}
	if got := f.s.RehomeTarget(ctx, "codex", tr); got != "" {
		t.Fatalf("codex: %q", got)
	}
	writeFile(t, tr, limit+`{"type":"user","message":{"content":"ok"}}`+"\n"+`{"type":"assistant","message":{"content":[]}}`+"\n")
	if got := f.s.RehomeTarget(ctx, "claude", tr); got != "work" {
		t.Fatalf("no limit hit: the session still follows the active account: %q", got)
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

func TestReturnToOwnerAndInstructions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	work, err := f.s.AddAccount("claude", "work")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.s.Dirs.ClaudeJSON, `{"oauthAccount":{"accountUuid":"acc-default"}}`)
	writeFile(t, filepath.Join(work.Dir, ".claude.json"), `{"oauthAccount":{"accountUuid":"acc-work"}}`)

	// The original, owned by the default account, sits in work's folder after a move.
	held := filepath.Join(work.Dir, "projects", "D--proj", "s.jsonl")
	writeFile(t, held, `{"type":"user"}`+"\n"+`{"type":"session-owner","accountUuid":"acc-default"}`+"\n")
	f.s.ReturnToOwner(ctx, "claude", held)
	home := filepath.Join(f.home, ".claude", "projects", "D--proj", "s.jsonl")
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("original not back with its owner: %v", err)
	}
	// Claude writes a last row at the old place: it joins the original.
	writeFile(t, held, `{"type":"cost-state"}`+"\n")
	f.s.ReturnToOwner(ctx, "claude", held)
	if _, err := os.Stat(held); err == nil {
		t.Fatal("late rows left behind")
	}
	data, _ := os.ReadFile(home)
	if !strings.Contains(string(data), "cost-state") {
		t.Fatalf("late rows lost: %s", data)
	}

	// A profile imports the global CLAUDE.md once.
	writeFile(t, filepath.Join(f.home, ".claude", "CLAUDE.md"), "# global\n")
	writeFile(t, filepath.Join(work.Dir, "CLAUDE.md"), "# mine")
	f.s.keepGlobalInstructions(work)
	f.s.keepGlobalInstructions(work)
	got, _ := os.ReadFile(filepath.Join(work.Dir, "CLAUDE.md"))
	if strings.Count(string(got), "@~/.claude/CLAUDE.md") != 1 || !strings.HasPrefix(string(got), "# mine\n") {
		t.Fatalf("profile CLAUDE.md: %q", got)
	}
}
