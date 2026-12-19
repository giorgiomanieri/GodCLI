package chat

import (
	"errors"
	"testing"
)

func TestSendToBackgroundRefuses(t *testing.T) {
	s := &Service{running: map[key]*live{}}
	if err := s.SendToBackground("codex", "s1"); !errors.Is(err, ErrNoBackground) {
		t.Fatalf("codex: %v, want ErrNoBackground", err)
	}
	if err := s.SendToBackground("claude", "s1"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("not running: %v, want ErrNotRunning", err)
	}
}
