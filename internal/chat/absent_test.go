package chat

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Nobody answers: a permission is refused and leaves the screen, a question stays for later, a
// plan waits, and nothing is ever approved by itself.
func TestNobodyAnswers(t *testing.T) {
	s := New(Config{HookToken: "t", ClaudeSettings: filepath.Join(t.TempDir(), "settings.json")})
	s.absentAfter = 300 * time.Millisecond
	k := key{"claude", "s1"}
	s.byTerminal["term1"], s.running[k] = k, &live{terminalID: "term1", ready: true}
	ask := func(ctx context.Context, tool string) string {
		return string(s.HandleHook(ctx, "PermissionRequest", map[string]any{"godcli_terminal_id": "term1", "session_id": "s1", "tool_name": tool, "tool_input": map[string]any{"command": "rm -rf x"}}))
	}
	start := time.Now()
	if out := ask(context.Background(), "Bash"); !strings.Contains(out, "\"deny\"") || !strings.Contains(out, "NOT approved") || time.Since(start) < 300*time.Millisecond {
		t.Fatalf("permission: %s", out)
	}
	if left := s.Permissions.ForSession("claude", "s1"); len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	if out := ask(context.Background(), "AskUserQuestion"); !strings.Contains(out, "\"deny\"") || !strings.Contains(out, "stays on their screen") {
		t.Fatalf("question: %s", out)
	}
	if left := s.Permissions.ForSession("claude", "s1"); len(left) != 1 || !left[0].Later {
		t.Fatalf("question left: %+v", left)
	}
	short := func(tool string) string {
		ctx, stop := context.WithTimeout(context.Background(), 600*time.Millisecond)
		defer stop()
		return ask(ctx, tool)
	}
	if out := short("ExitPlanMode"); out != "" {
		t.Fatalf("plan: %s", out)
	}
	if err := s.SetGoesOnAlone(false); err != nil || s.GoesOnAlone() {
		t.Fatal("still on", err)
	}
	if out := short("Bash"); out != "" {
		t.Fatalf("turned off: %s", out)
	}
	if err := s.SetGoesOnAlone(true); err != nil || !s.GoesOnAlone() {
		t.Fatal("still off", err)
	}
	// Nested under another session, the request goes to it, and has as long again.
	asked := make(chan PermissionRequest, 1)
	s.Delegate = func(r PermissionRequest) bool { asked <- r; return true }
	go func() {
		r := <-asked
		if now, ok := s.Permissions.Get(r.ID); ok && now.Delegated {
			s.Permissions.Answer(r.ID, &Decision{Behavior: "allow"})
		}
	}()
	if out := ask(context.Background(), "Bash"); !strings.Contains(out, "\"allow\"") {
		t.Fatalf("delegated: %s", out)
	}
	start = time.Now()
	if out := ask(context.Background(), "Bash"); !strings.Contains(out, "NOT approved") || time.Since(start) < 600*time.Millisecond {
		t.Fatalf("no answer from the session above: %s", out)
	}
	<-asked
	s.Delegate = nil
	// An answer given in time counts.
	s.absentAfter = 5 * time.Second
	out := make(chan string, 1)
	go func() { out <- ask(context.Background(), "Bash") }()
	for range 100 {
		for _, r := range s.Permissions.holding("claude", "s1") {
			s.Permissions.Answer(r.ID, &Decision{Behavior: "allow"})
		}
		select {
		case o := <-out:
			if !strings.Contains(o, "\"allow\"") {
				t.Fatalf("answered: %s", o)
			}
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatal("the answer was lost")
}
