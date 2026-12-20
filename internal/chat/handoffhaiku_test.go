package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConversationForHandoff(t *testing.T) {
	p := filepath.Join(t.TempDir(), "SID.jsonl")
	row := func(typ, uuid, content string) string {
		return `{"type":"` + typ + `","uuid":"` + uuid + `","sessionId":"SID","timestamp":"2026-12-20T10:00:00.000Z","message":{"role":"` + typ + `","content":` + content + `}}`
	}
	lines := []string{
		row("user", "u1", `"Obiettivo: rifare il login"`),
		row("assistant", "a1", `[{"type":"text","text":"Fatto in auth.go"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]`),
	}
	os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	got, err := conversationForHandoff(p, "claude", "SID")
	if err != nil || !strings.Contains(got, "Obiettivo: rifare il login") || !strings.Contains(got, "Fatto in auth.go") || strings.Contains(got, "ls") {
		t.Fatalf("conversation %q %v", got, err)
	}

	// A long one keeps its start and its end.
	long := []string{row("user", "u0", `"INIZIO"`)}
	filler := strings.Repeat("x", 1000)
	for i := 0; i < 400; i++ {
		long = append(long, row("assistant", "a"+strings.Repeat("1", i%5+1), `"`+filler+`"`))
	}
	long = append(long, row("user", "u9", `"FINE"`))
	os.WriteFile(p, []byte(strings.Join(long, "\n")+"\n"), 0o600)
	got, _ = conversationForHandoff(p, "claude", "SID")
	if !strings.HasPrefix(got, "INIZIO") || !strings.HasSuffix(got, "FINE") || len(got) > haikuHead+haikuTail+200 || !strings.Contains(got, "omessa") {
		t.Fatalf("long conversation: %d bytes, start %q end %q", len(got), got[:10], got[len(got)-10:])
	}
}
