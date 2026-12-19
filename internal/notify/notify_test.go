package notify

import (
	"testing"
	"time"
)

func TestNotes(t *testing.T) {
	tr := NewTracker()
	now := time.Unix(1000, 0)
	tr.now = func() time.Time { return now }

	n, ok := tr.FromJSON([]byte(`{"type":"permission","request":{"provider":"claude","sessionId":"s1","toolName":"Bash","input":{"command":"ls   -la"}}}`))
	if !ok || n.Kind != Permission || n.Title != "Claude chiede un permesso" || n.Body != "Bash: ls -la" || n.SessionID != "s1" || n.Provider != "claude" {
		t.Fatalf("permission %+v", n)
	}
	if n, ok := tr.Note(map[string]any{"type": "permission_resolved", "sessionId": "s1"}); !ok || n.Kind != Dismiss {
		t.Fatalf("dismiss %+v", n)
	}
	if n, ok := tr.Note(map[string]any{"type": "attention", "provider": "codex", "sessionId": "s2", "reason": "waits"}); !ok || n.Kind != Attention || n.Title != "Codex ha bisogno di te" {
		t.Fatalf("attention %+v", n)
	}
	working := map[string]any{"type": "activity", "provider": "claude", "sessionId": "s3", "state": "working"}
	idle := map[string]any{"type": "activity", "provider": "claude", "sessionId": "s3", "state": "idle"}
	tr.Note(working)
	now = now.Add(5 * time.Second)
	if _, ok := tr.Note(idle); ok {
		t.Fatal("a quick turn was notified")
	}
	tr.Note(working)
	now = now.Add(TurnThreshold)
	if n, ok := tr.Note(idle); !ok || n.Kind != TurnDone || n.SessionID != "s3" {
		t.Fatalf("long turn %+v %v", n, ok)
	}
	if _, ok := tr.FromJSON([]byte(`{"type":"message"}`)); ok {
		t.Fatal("other events are not notifications")
	}
}
