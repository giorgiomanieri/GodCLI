package chat

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// End closes a session in the middle of a turn, with the programs its CLI started: a file one of
// them holds can be deleted afterwards.
func TestEndClosesAWorkingSession(t *testing.T) {
	dir := t.TempDir()
	held := filepath.Join(dir, "held.jsonl")
	terms := terminals.NewManager()
	s := New(Config{Terminals: terms})
	term, err := terms.Start(terminals.Request{Kind: terminals.Shell, Dir: os.TempDir(), Cols: 200, Rows: 30})
	if err != nil {
		t.Skip(err)
	}
	k := key{"codex", "busy"}
	s.running[k] = &live{terminalID: term.ID, ready: true, state: "working"}
	s.byTerminal[term.ID] = k
	_, _ = term.Write([]byte("cmd /c \"ping -n 120 127.0.0.1 > " + held + "\"\r"))
	for i := 0; ; i++ {
		if _, err := os.Stat(held); err == nil {
			break
		}
		if i > 200 {
			_ = terms.Kill(term.ID)
			t.Skip("the shell did not start the program")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if os.Remove(held) == nil {
		t.Fatal("the file was not held")
	}
	if s.Stop("codex", "busy") {
		t.Fatal("Stop closed a working session")
	}
	if !s.End("codex", "busy") || s.TerminalOf("codex", "busy") != "" {
		t.Fatal("not ended")
	}
	for i := 0; i < 10; i++ {
		if err = os.Remove(held); err == nil {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("still held: %v", err)
	}
	if !s.End("codex", "busy") {
		t.Fatal("a session not running")
	}
}
