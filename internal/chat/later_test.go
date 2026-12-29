package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A message for a session that asks the person something frees it; the question stays open, and
// the answer goes to the session as a message.
func TestPostponedQuestion(t *testing.T) {
	s := New(Config{HookToken: "t"})
	k := key{"claude", "s1"}
	l := &live{terminalID: "term1", ready: true, question: true}
	s.byTerminal["term1"], s.running[k] = k, l
	client, done := s.Bus.Connect()
	defer done()
	hook := func(event, tool string, in any) []byte {
		return s.HandleHook(context.Background(), event, map[string]any{"godcli_terminal_id": "term1", "session_id": "s1", "tool_name": tool, "tool_input": in})
	}
	hook("UserPromptSubmit", "", nil)
	if s.PostponeQuestions("claude", "s1") {
		t.Fatal("nothing to postpone")
	}
	out := make(chan []byte, 1)
	go func() {
		out <- hook("PermissionRequest", "AskUserQuestion", map[string]any{"questions": []any{map[string]any{"question": "Quale?"}}})
	}()
	waitActivity(t, client.Out, "waiting")
	if !s.PostponeQuestions("claude", "s1") {
		t.Fatal("not postponed")
	}
	select {
	case b := <-out:
		if !strings.Contains(string(b), `"deny"`) || !strings.Contains(string(b), "has not answered yet") {
			t.Fatalf("hook: %s", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the hook still waits")
	}
	if st := s.State("claude", "s1"); st != "working" {
		t.Fatalf("state %q", st)
	}
	open := s.Permissions.ForSession("claude", "s1")
	if len(open) != 1 || !open[0].Later || s.hookAsks(k) || s.PostponeQuestions("claude", "s1") {
		t.Fatalf("open: %+v", open)
	}
	text := LaterAnswer(open[0], json.RawMessage(`{"answers":{"Quale?":"La prima"}}`))
	if !strings.Contains(text, "Quale?") || !strings.HasSuffix(text, "La prima") {
		t.Fatalf("text %q", text)
	}
	// Its terminal is gone here: the send fails without a folder, and the question comes back.
	s.mu.Lock()
	delete(s.running, k)
	s.mu.Unlock()
	if err := s.AnswerLater(context.Background(), open[0].ID, "\x00"); err == nil || len(s.Permissions.ForSession("claude", "s1")) != 1 {
		t.Fatalf("an answer not sent lost its question: %v", err)
	}
	if err := s.AnswerLater(context.Background(), open[0].ID, ""); err != nil || len(s.Permissions.ForSession("claude", "s1")) != 0 {
		t.Fatalf("closed: %v", err)
	}
}

// A permission asked beside a question still holds the session.
func TestPermissionIsNotPostponed(t *testing.T) {
	s := New(Config{})
	s.Permissions.Open(PermissionRequest{Provider: "claude", SessionID: "s1", ToolName: "AskUserQuestion"})
	s.Permissions.Open(PermissionRequest{Provider: "claude", SessionID: "s1", ToolName: "Bash"})
	if s.PostponeQuestions("claude", "s1") || len(s.Permissions.holding("claude", "s1")) != 2 {
		t.Fatal("postponed")
	}
}
