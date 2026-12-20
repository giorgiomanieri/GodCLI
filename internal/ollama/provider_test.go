package ollama

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

type echoBackend struct{ system *string }

func (b echoBackend) Next(_ context.Context, msgs []Message, _ []map[string]any) (Message, error) {
	*b.system = msgs[0].Content
	return Message{Role: "assistant", Content: "ok"}, nil
}

// TestGoingOnTellsTheStart: a turn of a session that goes on says it started too,
// or the send waits for it until it gives up and the chat cannot send again.
func TestGoingOnTellsTheStart(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cat := catalog.New(db, catalog.Roots{})
	cat.SetMirrors(filepath.Join(dir, "mirrors"))
	var system string
	p := NewEngine(cat, Engine{Name: "api", Transcript: transcript.ProviderAPI, Label: "API",
		DefaultModel: func(context.Context) (string, error) { return "fake/m", nil },
		Backend:      func(string) (Backend, error) { return echoBackend{&system}, nil }})
	var started []string
	ev := chat.TurnEvents{Started: func(id string) { started = append(started, id) }, Activity: func(string) {}, Text: func(string) {}}
	rules := func(id string) string { return "# Work queue " + id }
	if err := p.RunTurn(t.Context(), chat.Turn{Cwd: dir, Text: "uno", System: rules}, ev); err != nil || len(started) != 1 {
		t.Fatalf("first turn: %v %v", err, started)
	}
	if !strings.HasSuffix(system, "# Work queue "+started[0]) {
		t.Fatalf("a new session does not get the rules with its id: %q", system)
	}
	if err := p.RunTurn(t.Context(), chat.Turn{SessionID: started[0], Cwd: dir, Text: "due", System: func(string) string { return "nuove regole" }}, ev); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(system, "nuove regole") || strings.Contains(system, "# Work queue") {
		t.Fatalf("a session that goes on does not get the current rules: %q", system)
	}
	if len(started) != 2 || started[1] != started[0] {
		t.Fatalf("the second turn did not say it started: %v", started)
	}
}
