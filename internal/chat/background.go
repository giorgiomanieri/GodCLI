package chat

import (
	"errors"
)

// ErrNoBackground: the agent has no key that moves its running work to the background.
var ErrNoBackground = errors.New("this agent cannot move its work to the background")

// ErrNotRunning: the session's CLI does not run in GodCLI.
var ErrNotRunning = errors.New("the session is not running in GodCLI")

// backgroundKey is Ctrl+B, the key Claude Code moves a running Bash command or agent to the background with.
const backgroundKey = 0x02

// SendToBackground moves the running Bash command or agent of a Claude session to
// the background, as Ctrl+B in its terminal: the turn goes on without waiting for it.
func (s *Service) SendToBackground(provider, sessionID string) error {
	if provider != "claude" {
		return ErrNoBackground
	}
	s.mu.Lock()
	l := s.running[key{provider, sessionID}]
	s.mu.Unlock()
	if l == nil {
		return ErrNotRunning
	}
	t, err := s.terms.Get(l.terminalID)
	if err != nil {
		return ErrNotRunning
	}
	_, err = t.Write([]byte{backgroundKey})
	return err
}
