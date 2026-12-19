package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// A session that is not running is resumed to clear it, which needs its folder.
func TestClearNotRunning(t *testing.T) {
	s := New(Config{Terminals: terminals.NewManager()})
	ctx := context.Background()
	if err := s.Clear(ctx, "codex", "0f9a1c2e-1111-2222-3333-444455556666", "."); err == nil {
		t.Error("Codex cleared")
	}
	if err := s.Clear(ctx, "claude", "../x", "."); err == nil {
		t.Error("invalid id accepted")
	}
	err := s.Clear(ctx, "claude", "0f9a1c2e-1111-2222-3333-444455556666", "")
	if err == nil || !strings.Contains(err.Error(), "cartella") {
		t.Errorf("no folder: %v", err)
	}
}
