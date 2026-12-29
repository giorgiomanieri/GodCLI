package chat

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// An interrupted Codex turn writes turn_aborted and no task_complete.
func TestInterruptedCodexTurnEnds(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout.jsonl")
	data := `{"type":"event_msg","payload":{"type":"task_started"}}
{"type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}
`
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{Terminals: terminals.NewManager()})
	k := key{"codex", "01a29d98-cac6-7562-af14-515e8fe2eb14"}
	cwd := t.TempDir()
	plan := filepath.Join(coda.TurnDir(cwd), k.session+".json")
	os.MkdirAll(coda.TurnDir(cwd), 0o755)
	os.WriteFile(plan, []byte(`{"titolo":"x","passi":[]}`), 0o600)
	s.running[k] = &live{path: p, cwd: cwd}
	done, cancel := s.waitTurn(k)
	defer cancel()
	s.scanCodexTurns(t.Context())
	select {
	case msg := <-done:
		if msg != "" {
			t.Errorf("answer of an interrupted turn: %q", msg)
		}
	default:
		t.Error("who waits for the turn still waits")
	}
	if _, err := os.Stat(plan); !os.IsNotExist(err) {
		t.Errorf("the turn plan is still there: %v", err)
	}
	if got := s.running[k].state; got != "idle" {
		t.Errorf("state = %q, want idle", got)
	}
}
