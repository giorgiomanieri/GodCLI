package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestAnsweredQuestions(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	req := chat.PermissionRequest{ID: "r1", Provider: "claude", SessionID: "s1", ToolName: "AskUserQuestion",
		Input: json.RawMessage(`{"questions":[{"question":"Quale?","header":"Scelta","options":[{"label":"A"},{"label":"B"}]}]}`), CreatedAt: time.Now()}
	// The answer as the card sends it: the input with the answers.
	saveAnswered(ctx, db, req, json.RawMessage(`{"questions":[{"question":"Quale?","header":"Scelta","options":[{"label":"A"},{"label":"B"}]}],"answers":{"Quale?":"B"}}`))
	// Not a question, or no answers: nothing kept.
	saveAnswered(ctx, db, chat.PermissionRequest{ID: "r2", Provider: "claude", SessionID: "s1", ToolName: "Bash"}, json.RawMessage(`{"answers":{"x":"y"}}`))
	saveAnswered(ctx, db, chat.PermissionRequest{ID: "r3", Provider: "claude", SessionID: "s1", ToolName: "AskUserQuestion", Input: req.Input}, json.RawMessage(`{}`))
	// Saved twice: kept once.
	saveAnswered(ctx, db, req, json.RawMessage(`{"answers":{"Quale?":"A"}}`))
	list, err := answeredFor(ctx, db, "claude", "s1")
	if err != nil || len(list) != 1 {
		t.Fatalf("list %+v %v", list, err)
	}
	if list[0].Answers["Quale?"] != "B" || len(list[0].Questions) == 0 {
		t.Fatalf("row %+v", list[0])
	}
	if other, _ := answeredFor(ctx, db, "claude", "s2"); len(other) != 0 {
		t.Fatalf("other session %+v", other)
	}
}
