package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/terminals"
)

const failedTurn = `{"type":"event_msg","payload":{"type":"task_started"}}
{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null,"error":{"message":"We couldn't read it.","codex_error_info":"bad_request"}}}
`

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestStuckCodexSession(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout.jsonl")
	add := func(s string) {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	s := New(Config{Terminals: terminals.NewManager()})
	told := make(chan string, 5)
	s.OnStuck = func(_, id, reason string) { told <- id + " " + reason }
	k := key{"codex", "01a29d98-cac6-7562-af14-515e8fe2eb14"}
	s.running[k] = &live{path: p, cwd: t.TempDir(), ready: true}
	settled := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.running[k].repairing
	}

	add(failedTurn)
	s.scanCodexTurns(t.Context())
	eventually(t, "still repairing", settled)
	if got := s.Stuck(k.provider, k.session); got != "" {
		t.Fatalf("stuck after one failure: %q", got)
	}
	add(failedTurn)
	s.scanCodexTurns(t.Context())
	eventually(t, "not stuck", func() bool { return s.Stuck(k.provider, k.session) != "" })
	select {
	case got := <-told:
		if !strings.Contains(got, "We couldn't read it.") {
			t.Fatal(got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the session above was not told")
	}
	if a := s.Activity(); len(a) != 1 || a[0].State != "waiting" || len(a[0].Asks) != 1 {
		t.Fatalf("activity: %+v", a)
	}
	// It still takes messages, and one that works ends it.
	if got := s.State(k.provider, k.session); got != "idle" {
		t.Fatalf("state: %q", got)
	}
	eventually(t, "still repairing", settled)
	add(`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"ok"}}` + "\n")
	s.scanCodexTurns(t.Context())
	if got := s.Stuck(k.provider, k.session); got != "" {
		t.Fatalf("still stuck: %q", got)
	}
}

func TestDropUnreadableKeepsACopy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout.jsonl")
	before := `{"type":"session_meta"}` + "\n" +
		`{"type":"compacted","payload":{"replacement_history":[{"output":[{"type":"input_audio","audio_url":"data:audio/mpeg;base64,SUQzBAAAAAAAI1RTU0UAAAAPAAADTGF2ZjYzLjE2LjEwMAAAAAAAAAAAAAAA"}]}]}}` + "\n" +
		`{"type":"half`
	if err := os.WriteFile(p, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := dropUnreadable(p, ""); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if b, _ := os.ReadFile(p); string(b) != before {
		t.Fatal("counting changed the file")
	}
	if n, err := dropUnreadable(p, p+repairSuffix); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	after, _ := os.ReadFile(p)
	if strings.Contains(string(after), "base64") || !strings.HasPrefix(string(after), `{"type":"session_meta"}`+"\n") || !strings.HasSuffix(string(after), `{"type":"half`) {
		t.Fatalf("%s", after)
	}
	if b, _ := os.ReadFile(p + repairSuffix); string(b) != before {
		t.Fatal("no copy of the file as it was")
	}
}
