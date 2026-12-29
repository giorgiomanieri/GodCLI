package chat

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCodexCompactsAt272k(t *testing.T) {
	want := []string{"model_auto_compact_token_limit=272000"}
	home, account := t.TempDir(), t.TempDir()
	s := &Service{codexHome: home}
	if got := s.TerminalCodexConfig(nil); !slices.Equal(got, want) {
		t.Fatalf("no config.toml: %q", got)
	}
	os.WriteFile(filepath.Join(home, "config.toml"), []byte("model = \"x\"\n# model_auto_compact_token_limit = 1\n"), 0o600)
	if got := s.TerminalCodexConfig(nil); !slices.Equal(got, want) {
		t.Fatalf("commented out: %q", got)
	}
	// The account's folder decides, not the default one.
	os.WriteFile(filepath.Join(account, "config.toml"), []byte("model_auto_compact_token_limit = 200000\n"), 0o600)
	if got := s.TerminalCodexConfig([]string{"CODEX_HOME=" + account}); got != nil {
		t.Fatalf("the user's own threshold was replaced: %q", got)
	}
}
