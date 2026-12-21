package notify

import (
	"strings"
	"testing"
)

func TestQuestionNote(t *testing.T) {
	tr := NewTracker()
	n, ok := tr.FromJSON([]byte(`{"type":"permission","request":{"provider":"claude","sessionId":"s1","toolName":"AskUserQuestion","input":{"questions":[{"question":"Quale colore preferisci per il tema?","header":"Tema","options":[]},{"question":"E il font?","header":"Font"}]}}}`))
	if !ok || n.Kind != Permission {
		t.Fatalf("question note: %+v %v", n, ok)
	}
	if n.Title != "Claude ti chiede: Tema" {
		t.Fatalf("title %q", n.Title)
	}
	if !strings.HasPrefix(n.Body, "Quale colore preferisci per il tema?") || !strings.HasSuffix(n.Body, "(+1)") {
		t.Fatalf("body %q", n.Body)
	}
	// Without questions it stays a permission request.
	n, _ = tr.FromJSON([]byte(`{"type":"permission","request":{"provider":"claude","sessionId":"s1","toolName":"AskUserQuestion","input":{}}}`))
	if !strings.Contains(n.Title, "permesso") {
		t.Fatalf("empty question: %+v", n)
	}
}
