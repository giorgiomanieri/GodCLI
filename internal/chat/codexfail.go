package chat

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/media"
)

// A Codex turn that fails is only a line in its rollout: from outside the session looks idle, as
// one that answered. When its model's API refuses the conversation itself, every later turn fails
// the same way. An attachment no model can read is taken out, and the session goes on; for
// anything else the session shows that it is stuck.

const (
	// stuckAfter is how many turns in a row must be refused for the same reason.
	stuckAfter = 2
	// maxRepairs bounds the repairs of a session while GodCLI runs.
	maxRepairs = 3
	// repairSuffix is added to the copy of the rollout as it was: no longer a .jsonl, nobody reads it.
	repairSuffix = ".before-repair"
)

// repairMessage starts the session again after a repair (its header: transcript.sessionHeader).
const repairMessage = "[Message from GodCLI's session care, not typed by the user]\n" +
	"An attachment that could not be read was removed from this conversation, which had made every turn fail.\n" +
	"In its place there is the text \"[GodCLI removed …]\". Do not count on what it held, and go on with what you were last asked."

// turnFailed takes note of a turn that ended with an error.
func (s *Service) turnFailed(k key, e turnEvent) {
	if !e.refused {
		return // limits, sign-in and network: the next turn may well work
	}
	s.mu.Lock()
	l := s.running[k]
	if l == nil {
		s.mu.Unlock()
		return
	}
	if l.failure != e.failed {
		l.failure, l.failures = e.failed, 0
	}
	l.failures++
	again, told := l.failures >= stuckAfter, l.stuck != ""
	path := l.path
	repair := !l.repairing && s.repairs[k] < maxRepairs
	l.repairing = l.repairing || repair
	s.mu.Unlock()
	go func() {
		if repair {
			repaired := s.repairCodex(k, path)
			s.mu.Lock()
			l.repairing = false
			s.mu.Unlock()
			if repaired {
				return
			}
		}
		if again {
			s.setStuck(k, e.failed, !told)
		}
	}()
}

// setStuck shows that a session cannot go on; the first time it also tells the person and the session above.
func (s *Service) setStuck(k key, reason string, tell bool) {
	s.mu.Lock()
	l := s.running[k]
	if l == nil || l.failures < stuckAfter {
		s.mu.Unlock()
		return
	}
	l.stuck = reason
	terminalID, cwd, above := l.terminalID, l.cwd, s.OnStuck
	s.mu.Unlock()
	s.publish(k, "", "")
	if !tell {
		return
	}
	slog.Warn("session stuck", "provider", k.provider, "session", k.session, "reason", reason)
	s.Bus.Broadcast(Event{"type": "attention", "provider": k.provider, "sessionId": k.session, "cwd": cwd, "terminalId": terminalID,
		"reason": agentName[k.provider] + " è bloccato: ogni turno fallisce con «" + reason + "»"})
	if above != nil {
		above(k.provider, k.session, reason)
	}
}

// turnWorked ends a run of failures.
func (s *Service) turnWorked(k key) {
	s.mu.Lock()
	l := s.running[k]
	was := l != nil && l.stuck != ""
	if l != nil {
		l.failure, l.failures, l.stuck = "", 0, ""
	}
	s.mu.Unlock()
	if was {
		s.publish(k, "", "")
	}
}

// Stuck is why every turn of a running session fails ("" when it does not).
func (s *Service) Stuck(provider, sessionID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.running[key{provider, sessionID}]; l != nil {
		return l.stuck
	}
	return ""
}

// repairCodex takes the unreadable attachments out of a session's rollout and starts it again;
// false when there are none, or it could not.
func (s *Service) repairCodex(k key, path string) bool {
	if n, err := dropUnreadable(path, ""); err != nil || n == 0 {
		return false
	}
	s.mu.Lock()
	l := s.running[k]
	if l == nil || l.turn == "working" || len(l.queue) > 0 {
		s.mu.Unlock()
		return false // the next failure tries again
	}
	cwd := l.cwd
	s.repairs[k]++
	s.mu.Unlock()
	if !s.End(k.provider, k.session) {
		slog.Warn("session not repaired: its Codex did not close", "session", k.session)
		return false
	}
	n, err := dropUnreadable(path, path+repairSuffix)
	if err != nil {
		// Closed but whole: the person finds it as it was, and the next message resumes it.
		slog.Warn("session not repaired", "session", k.session, "error", err)
		return false
	}
	slog.Info("session repaired", "session", k.session, "removed", n, "copy", path+repairSuffix)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, _, err := s.Send(ctx, SendRequest{Provider: k.provider, SessionID: k.session, Cwd: cwd, Text: repairMessage}); err != nil {
		slog.Warn("repaired session not started", "session", k.session, "error", err)
	}
	return true
}

// dropUnreadable counts the attachments of a rollout no model can read. With backup it also takes
// them out, and keeps the file as it was there (or beside it, when there is one already).
func dropUnreadable(path, backup string) (count int, err error) {
	in, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	var out *bufio.Writer
	var f *os.File
	tmp := path + ".repairing"
	if backup != "" {
		if f, err = os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err != nil {
			return 0, err
		}
		defer os.Remove(tmp)
		defer f.Close()
		out = bufio.NewWriterSize(f, 1<<20)
	}
	r := bufio.NewReaderSize(in, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		fixed, n := media.DropUnreadable(line)
		count += n
		if out != nil {
			if _, err := out.Write(fixed); err != nil {
				return 0, err
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if out == nil {
		return count, nil
	}
	if err := errors.Join(out.Flush(), f.Close(), in.Close()); err != nil {
		return 0, err
	}
	if _, err := os.Stat(backup); err == nil {
		backup = strings.TrimSuffix(backup, repairSuffix) + "." + time.Now().Format("150405.000") + repairSuffix
	}
	if err := os.Rename(path, backup); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return 0, errors.Join(err, os.Rename(backup, path))
	}
	return count, nil
}
