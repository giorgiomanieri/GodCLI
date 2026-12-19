package chat

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/terminals"
)

func TestInterruptedTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	write := func(s string) int64 {
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return int64(len(s))
	}
	asst := `{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}]}}` + "\n"
	stop := `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}` + "\n"
	if lastLineInterrupted(path, write(asst)) {
		t.Error("assistant line taken for an interrupt")
	}
	if !lastLineInterrupted(path, write(asst+stop)) {
		t.Error("interrupt not seen")
	}
	if lastLineInterrupted(path, write(stop+asst)) {
		t.Error("an old interrupt ends a new turn")
	}

	s := New(Config{Terminals: terminals.NewManager()})
	k := key{"claude", "0f9a1c2e-1111-2222-3333-444455556666"}
	s.running[k] = &live{state: "working"}
	s.checkInterrupted(k, path) // last line is the assistant one
	if s.running[k].state != "working" {
		t.Fatal("ended without an interrupt")
	}
	write(asst + asst + stop) // the transcript grew
	s.checkInterrupted(k, path)
	if s.running[k].state != "idle" {
		t.Error("interrupted turn still working")
	}
}
