package chat

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/screen"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestSessionAboveAnswers(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO more_nested_sessions VALUES ('claude', 'kid', 'claude', 'top', 1, 1)"); err != nil {
		t.Fatal(err)
	}
	s := New(Config{DB: db, HookToken: "t", ClaudeSettings: filepath.Join(t.TempDir(), "settings.json")})
	s.absentAfter = 300 * time.Millisecond
	kid, top := key{"claude", "kid"}, key{"claude", "top"}
	above := &live{terminalID: "t2", ready: true, permissionMode: "bypassPermissions"}
	s.byTerminal["t1"], s.running[kid] = kid, &live{terminalID: "t1", ready: true, turn: "working"}
	s.byTerminal["t2"], s.running[top] = top, above
	ask := func(term, tool string) (string, time.Duration) {
		start := time.Now()
		id := s.byTerminal[term].session
		out := s.HandleHook(context.Background(), "PermissionRequest", map[string]any{"godcli_terminal_id": term, "session_id": id, "tool_name": tool, "tool_input": map[string]any{"command": "x"}})
		return string(out), time.Since(start)
	}
	// It runs without confirmations: it answers at once, and the person is not asked.
	shown, state := -1, ""
	s.Delegate = func(r PermissionRequest) bool {
		shown, state = len(s.Permissions.ForSession("claude", "kid")), s.State("claude", "kid")
		s.Permissions.Answer(r.ID, &Decision{Behavior: "allow"})
		return true
	}
	if out, took := ask("t1", "Bash"); !strings.Contains(out, "allow") || took > 250*time.Millisecond || shown != 0 || state == "waiting" {
		t.Fatalf("%s after %v, shown %d, state %s", out, took, shown, state)
	}
	// It does not answer: the person is asked, then the request is refused.
	s.Delegate = func(PermissionRequest) bool { return true }
	seen := make(chan int, 1)
	go func() { time.Sleep(450 * time.Millisecond); seen <- len(s.Permissions.ForSession("claude", "kid")) }()
	if out, took := ask("t1", "Bash"); !strings.Contains(out, "NOT approved") || took < 600*time.Millisecond || <-seen != 1 {
		t.Fatalf("%s after %v", out, took)
	}
	// It cannot be reached: the person is asked at once.
	s.Delegate = func(PermissionRequest) bool { return false }
	if out, took := ask("t1", "Bash"); !strings.Contains(out, "NOT approved") || took > 550*time.Millisecond {
		t.Fatalf("%s after %v", out, took)
	}
	// With confirmations of its own, both are asked.
	above.permissionMode = "default"
	s.Delegate = func(r PermissionRequest) bool {
		shown = len(s.Permissions.ForSession("claude", "kid"))
		s.Permissions.Answer(r.ID, &Decision{Behavior: "allow"})
		return true
	}
	if out, _ := ask("t1", "Bash"); !strings.Contains(out, "allow") || shown != 1 {
		t.Fatalf("%s shown %d", out, shown)
	}
	// Questions stay the person's, and so do the requests of a session that is not nested.
	s.Delegate = func(PermissionRequest) bool { t.Error("handed over"); return true }
	ask("t1", "AskUserQuestion")
	ask("t2", "Bash")
	// Its own answering tool is not asked about.
	if out, took := ask("t2", answerTool); !strings.Contains(out, "allow") || took > 100*time.Millisecond {
		t.Fatal(out)
	}
}

func TestYesAndNoOfCodex(t *testing.T) {
	p := &screen.Prompt{Options: []screen.Option{{Label: "Yes, proceed (y)"}, {Label: "Yes, and don't ask again"}, {Label: "No, and tell Codex what to do differently (esc)"}}}
	if y, n := optionLike(p, yesOption), optionLike(p, noOption); y != 0 || n != 2 {
		t.Fatal(y, n)
	}
}
