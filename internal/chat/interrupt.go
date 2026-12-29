package chat

import (
	"bytes"
	"io"
	"os"
)

// Claude Code sends no Stop hook when a turn is interrupted (Esc), so the
// interface would show it working until the next turn. GodCLI ends it itself:
// at once when the interrupt comes from GodCLI, and from the transcript, which
// records "[Request interrupted…", when Esc was pressed in the terminal.

// markInterrupted shows the session idle again after an interrupted turn.
func (s *Service) markInterrupted(k key) {
	s.mu.Lock()
	l := s.running[k]
	busy := l != nil && (l.state == "working" || l.state == "waiting")
	s.mu.Unlock()
	if busy {
		// Interrupted at a question: it shows until Claude drops it, a moment later.
		s.publish(k, "idle", "")
		s.endTurn(k, "") // a handoff waiting for the answer must not wait on
	}
}

// checkInterrupted looks at the end of a working Claude session's transcript
// when it has grown, and ends the turn when it was interrupted.
func (s *Service) checkInterrupted(k key, path string) {
	if k.provider != "claude" || path == "" {
		return
	}
	s.mu.Lock()
	l := s.running[k]
	working := l != nil && l.state == "working"
	s.mu.Unlock()
	if !working {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	s.mu.Lock()
	if s.interruptSizes == nil {
		s.interruptSizes = map[key]int64{}
	}
	same := s.interruptSizes[k] == info.Size()
	s.interruptSizes[k] = info.Size()
	s.mu.Unlock()
	if same {
		return
	}
	if lastLineInterrupted(path, info.Size()) {
		s.markInterrupted(k)
	}
}

// lastLineInterrupted reports whether the last record of a transcript is the
// user line Claude Code writes when a turn is interrupted.
func lastLineInterrupted(path string, size int64) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	const tail = 16 << 10
	from := max(0, size-tail)
	buf := make([]byte, size-from)
	if _, err := f.ReadAt(buf, from); err != nil && err != io.EOF {
		return false
	}
	buf = bytes.TrimRight(buf, "\r\n ")
	if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
		buf = buf[i+1:]
	}
	return bytes.Contains(buf, []byte(`"type":"user"`)) && bytes.Contains(buf, []byte(`[Request interrupted`))
}
