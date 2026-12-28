package chat

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/pty"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// waitActivity reads events until the session's activity is want.
func waitActivity(t *testing.T, out <-chan []byte, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case data := <-out:
			var e struct{ Type, State string }
			json.Unmarshal(data, &e)
			if e.Type == "activity" && e.State == want {
				return
			}
		case <-deadline:
			t.Fatalf("no activity %q", want)
		}
	}
}

// lastState is the last activity told before the events go quiet ("" for none).
func lastState(out <-chan []byte) string {
	last := ""
	for {
		select {
		case data := <-out:
			var e struct{ Type, State string }
			json.Unmarshal(data, &e)
			if e.Type == "activity" {
				last = e.State
			}
		case <-time.After(150 * time.Millisecond):
			return last
		}
	}
}

// Claude's other hooks are asynchronous: the PreToolUse of the very tool that asks, or the end
// of a tool running beside it, may reach GodCLI after the question.
func TestQuestionStaysWaitingWhenOtherHooksComeLate(t *testing.T) {
	s := New(Config{HookToken: "t"})
	k := key{"claude", "s1"}
	s.byTerminal["term1"] = k
	s.running[k] = &live{terminalID: "term1", ready: true}
	client, done := s.Bus.Connect()
	defer done()
	hook := func(ctx context.Context, event, tool string) {
		s.HandleHook(ctx, event, map[string]any{"godcli_terminal_id": "term1", "session_id": "s1", "tool_name": tool})
	}
	bg := context.Background()
	hook(bg, "UserPromptSubmit", "")
	go hook(bg, "PermissionRequest", "AskUserQuestion")
	waitActivity(t, client.Out, "waiting")
	other, giveUp := context.WithCancel(bg)
	defer giveUp()
	go hook(other, "PermissionRequest", "Bash")
	waitActivity(t, client.Out, "waiting")

	hook(bg, "PreToolUse", "AskUserQuestion")
	hook(bg, "PostToolUse", "Read")
	if got := lastState(client.Out); got == "working" {
		t.Fatal("a late hook hid the open question")
	}
	open := s.Permissions.ForSession("claude", "s1")
	if len(open) != 2 {
		t.Fatalf("%d open", len(open))
	}
	// One of two answered: the other still waits.
	for _, r := range open {
		if r.ToolName == "AskUserQuestion" {
			s.Permissions.Answer(r.ID, &Decision{Behavior: "allow"})
		}
	}
	if got := lastState(client.Out); got == "working" {
		t.Fatal("answering one question hid the other")
	}
	// Claude gives up on the other: nothing waits any more.
	giveUp()
	if got := lastState(client.Out); got != "working" {
		t.Fatalf("after the last question: %q", got)
	}
}

// Codex has no hooks: its screen says when it waits for an approval in the middle of a turn.
func TestCodexBlockedOnItsScreenIsWaiting(t *testing.T) {
	s := New(Config{})
	k := key{"codex", "s1"}
	s.byTerminal["term1"] = k
	s.running[k] = &live{terminalID: "term1", ready: true}
	client, done := s.Bus.Connect()
	defer done()
	screen, codex := io.Pipe()
	defer codex.Close()
	term := &terminals.Terminal{ID: "term1", Hub: pty.NewHub(screen, pty.HubOptions{})}
	go s.watchCodex(term)

	s.publish(k, "working", "")
	codex.Write([]byte("\x1b]7501;state=blo"))
	codex.Write([]byte("cked:app=codex\x07Allow this command?"))
	waitActivity(t, client.Out, "waiting")
	codex.Write([]byte("\x1b]7501;state=working:app=codex\x07"))
	waitActivity(t, client.Out, "working")
}

// A question dropped because its session ended says nothing: the end was told already.
func TestQuestionOfAnEndedSessionTellsNothing(t *testing.T) {
	s := New(Config{})
	client, done := s.Bus.Connect()
	defer done()
	s.publish(key{"claude", "gone"}, "", "")
	if got := lastState(client.Out); got != "" {
		t.Fatalf("told %q", got)
	}
}

// After an answer Claude works at once and its spinner redraws the screen without a pause: the
// question must still be seen to be gone, or the session stays "waiting" and keeps the messages.
func TestAnsweredQuestionIsGoneWhileTheScreenKeepsMoving(t *testing.T) {
	s := New(Config{HookToken: "t"})
	k := key{"claude", "s1"}
	s.byTerminal["term1"] = k
	s.running[k] = &live{terminalID: "term1", ready: true}
	out, claude := io.Pipe()
	defer claude.Close()
	term := &terminals.Terminal{ID: "term1", Hub: pty.NewHub(out, pty.HubOptions{})}
	go s.watchClaude(term, k, "", false)
	bg := context.Background()
	hook := func(event, tool string) {
		s.HandleHook(bg, event, map[string]any{"godcli_terminal_id": "term1", "session_id": "s1", "tool_name": tool})
	}
	state := func() (question, asking bool, shown string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		l := s.running[k]
		return l.question, l.asking, l.state
	}
	hook("UserPromptSubmit", "")
	go hook("PermissionRequest", "AskUserQuestion")
	claude.Write([]byte("Erase the disk?\r\n\r\n❯ 1. Yes\r\n  2. No\r\n\r\nEnter to select · Esc to cancel\r\n"))
	for i := 0; ; i++ {
		if q, _, _ := state(); q {
			break
		}
		if i > 60 {
			t.Fatal("the question was not seen")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, r := range s.Permissions.ForSession("claude", "s1") {
		s.Permissions.Answer(r.ID, &Decision{Behavior: "allow"})
	}
	// Claude leaves the question on screen for a moment, then works.
	time.Sleep(600 * time.Millisecond)
	if s.hasQuestion("term1") {
		t.Error("the question just answered was asked again")
	}
	claude.Write([]byte("\x1b[2J\x1b[H"))
	for i := 0; i < 40; i++ {
		claude.Write([]byte("\r* Working " + string(rune('a'+i%26))))
		time.Sleep(50 * time.Millisecond)
	}
	if q, asking, shown := state(); q || asking || shown != "working" {
		t.Fatalf("question %v, asking %v, state %q", q, asking, shown)
	}
}
