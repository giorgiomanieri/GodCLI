package chat

import (
	"os"
	"path/filepath"
	"testing"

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
	s.running[k] = &live{path: p}
	s.scanCodexTurns(t.Context())
	if got := s.running[k].state; got != "idle" {
		t.Errorf("state = %q, want idle", got)
	}
}
