package catalog

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/store"
)

// The folders of GodCLI's own chats (the skill creator's) are no projects.
func TestPrivateFoldersAreNoProjects(t *testing.T) {
	root, data := t.TempDir(), t.TempDir()
	roots := Roots{ClaudeProjects: filepath.Join(root, "projects"), CodexSessions: filepath.Join(root, "codex")}
	private := filepath.Join(data, "skill-creator")
	cwd, _ := json.Marshal(filepath.Join(private, "general"))
	path := filepath.Join(roots.ClaudeProjects, "x", "66666666-6666-6666-6666-666666666666.jsonl")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(`{"type":"user","uuid":"u","parentUuid":null,"sessionId":"66666666-6666-6666-6666-666666666666","cwd":`+string(cwd)+`,"timestamp":"2026-12-19T09:00:00.000Z","message":{"role":"user","content":"crea"}}
`), 0o600)
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := New(db, roots)
	c.Private = private
	c.Scan(context.Background())
	if ps, err := c.Projects(context.Background()); err != nil || len(ps) != 0 {
		t.Fatalf("projects: %+v %v", ps, err)
	}
}
