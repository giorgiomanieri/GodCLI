package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeModelsFromCatalog(t *testing.T) {
	accounts := t.TempDir()
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("HOME", os.Getenv("USERPROFILE"))
	s := New()
	s.ClaudeAccounts = accounts
	// No catalog: the built-in list.
	if m := s.claudeModels(); len(m) == 0 || m[0].ID != claudeModels[0].ID {
		t.Fatalf("fallback: %+v", m)
	}
	write := func(account, body string) {
		dir := filepath.Join(accounts, account, "cache", "model-catalog")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "x-cc.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("old", `{"fetchedAt":1,"catalog":{"config":{"models":[{"id":"claude-opus-5-5","name":"Opus 5.5","section":"main"}]}}}`)
	write("new", `{"fetchedAt":2,"catalog":{"config":{"models":[
		{"id":"claude-opus-5-6","name":"Opus 5.6","section":"main","runtime":{"effort_levels":["low","max"],"default_effort":"low"}},
		{"id":"claude-sonnet-5-6","name":"Sonnet 5.6","section":"main"},
		{"id":"claude-opus-5-5","name":"Opus 5.5","section":"overflow"},
		{"id":"bad; rm","name":"x","section":"main"}]}}}`)
	m := s.claudeModels()
	if len(m) != 2 || m[0].ID != "claude-opus-5-6" || m[0].Label != "Opus 5.6" || len(m[0].Efforts) != 2 || m[0].DefaultEffort != "low" || m[1].ID != "claude-sonnet-5-6" {
		t.Fatalf("catalog: %+v", m)
	}
	if d := s.claudeDefault(m); d != "claude-opus-5-6" {
		t.Fatalf("default %q", d)
	}
	if f := familyModel(m, "sonnet"); f != "claude-sonnet-5-6" {
		t.Fatalf("sonnet alias %q", f)
	}
}
