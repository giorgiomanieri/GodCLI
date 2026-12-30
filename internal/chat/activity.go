package chat

import (
	"slices"
	"time"
)

// maxSent is how many messages sent to a working session are remembered.
const maxSent = 10

// SessionActivity is what GodCLI itself sees a session do, for the work queue: no agent
// has to write it down.
type SessionActivity struct {
	Provider, SessionID, Cwd, State string
	// Sent are the messages sent while it was working or before it was ready: those its
	// transcript does not have yet still wait.
	Sent []string
	// SentAt is when each of Sent was sent; shorter or nil where that is not kept, for
	// messages GodCLI itself still holds.
	SentAt []time.Time
	// Asks names what waits for the person: the tool of each request, "" for a question
	// only its terminal shows.
	Asks []string
}

// Activity lists the sessions that run in GodCLI now.
func (s *Service) Activity() []SessionActivity {
	s.mu.Lock()
	out := []SessionActivity{}
	for k, l := range s.running {
		a := SessionActivity{Provider: k.provider, SessionID: k.session, Cwd: l.cwd, State: orIdle(l.state), Sent: slices.Clone(l.sent), SentAt: slices.Clone(l.sentAt)}
		if l.asking || l.question || l.stuck != "" {
			a.Asks = []string{""}
		}
		if l.stuck != "" && a.State == "idle" {
			a.State = "waiting"
		}
		out = append(out, a)
	}
	for k, t := range s.turns {
		a := SessionActivity{Provider: k.provider, SessionID: k.session, Cwd: t.cwd, State: orIdle(t.state)}
		for _, r := range t.queue {
			a.Sent = append(a.Sent, r.Text)
		}
		out = append(out, a)
	}
	s.mu.Unlock()
	out = slices.DeleteFunc(out, func(a SessionActivity) bool { return publicID(a.SessionID) == "" })
	for i := range out {
		if open := s.Permissions.ForSession(out[i].Provider, out[i].SessionID); len(open) > 0 {
			out[i].Asks = nil
			for _, p := range open {
				out[i].Asks = append(out[i].Asks, p.ToolName)
			}
		}
	}
	return out
}

// remember keeps a message sent to a session that cannot take it at once. s.mu held.
func (l *live) remember(text string) {
	if l.ready && l.state != "working" && l.state != "waiting" {
		l.sent, l.sentAt = nil, nil // the turn that had the earlier ones is over
		return
	}
	l.sent, l.sentAt = append(l.sent, text), append(l.sentAt, time.Now())
	if n := len(l.sent) - maxSent; n > 0 {
		l.sent, l.sentAt = l.sent[n:], l.sentAt[n:]
	}
}
