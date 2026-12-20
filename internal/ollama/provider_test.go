package ollama

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

type echoBackend struct{}

func (echoBackend) Next(context.Context, []Message, []map[string]any) (Message, error) {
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
	p := NewEngine(cat, Engine{Name: "api", Transcript: transcript.ProviderAPI, Label: "API",
		DefaultModel: func(context.Context) (string, error) { return "fake/m", nil },
		Backend:      func(string) (Backend, error) { return echoBackend{}, nil }})
	var started []string
	ev := chat.TurnEvents{Started: func(id string) { started = append(started, id) }, Activity: func(string) {}, Text: func(string) {}}
	if err := p.RunTurn(t.Context(), chat.Turn{Cwd: dir, Text: "uno"}, ev); err != nil || len(started) != 1 {
		t.Fatalf("first turn: %v %v", err, started)
	}
	if err := p.RunTurn(t.Context(), chat.Turn{SessionID: started[0], Cwd: dir, Text: "due"}, ev); err != nil {
		t.Fatal(err)
	}
	if len(started) != 2 || started[1] != started[0] {
		t.Fatalf("the second turn did not say it started: %v", started)
	}
}
