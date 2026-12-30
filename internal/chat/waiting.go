package chat

import (
	"slices"
	"time"

	"github.com/giorgiomanieri/godcli/internal/screen"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// A session shows "waiting" for as long as something in it waits for the person: a request
// held by a hook, or a question on its terminal's screen. What the turn does is kept apart:
// Claude's other hooks are asynchronous, so a tool's PreToolUse may come after the question it
// asks, and tools and subagents running beside it go on reporting work. None of them may hide
// the question.

// publish records what the turn of a session does ("" leaves it as it was) and tells the
// interfaces the state to show. tool is the one in use, or the one that asks.
func (s *Service) publish(k key, turn, tool string) {
	// One at a time, so the interfaces get the states in the order they were decided.
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	open := slices.DeleteFunc(s.Permissions.holding(k.provider, k.session), func(r PermissionRequest) bool { return r.Quiet })
	later := len(s.Permissions.ForSession(k.provider, k.session)) > len(open)
	s.mu.Lock()
	shown := turn
	asking := len(open) > 0
	if tp := s.turns[k]; tp != nil {
		if turn != "" {
			tp.turn = turn
		}
		shown = tp.turn
		if asking {
			shown = "waiting"
		}
		tp.state = orIdle(shown)
	} else if l := s.running[k]; l != nil {
		if turn != "" {
			l.turn = turn
		}
		shown = l.turn
		asking = asking || l.asking && !l.askingQuietly
		if asking {
			shown = "waiting"
		}
		l.state = orIdle(shown)
	} else if asking {
		shown = "waiting"
	} else if turn == "" {
		// It has ended meanwhile, and that was told.
		s.mu.Unlock()
		return
	}
	background := false
	if l := s.running[k]; l != nil {
		// Shown as waiting for the person, but not kept so: it still takes messages.
		if l.stuck != "" && orIdle(shown) == "idle" {
			shown = "waiting"
		}
		background = l.background && orIdle(shown) == "idle"
	}
	s.mu.Unlock()
	if publicID(k.session) == "" {
		return
	}
	e := Event{"type": "activity", "provider": k.provider, "sessionId": k.session, "state": orIdle(shown)}
	if background {
		e["background"] = true
	}
	if later {
		e["asks"] = true // it goes on, but a question of its still waits for the person
	}
	if tool == "" && len(open) > 0 {
		tool = open[0].ToolName
	}
	if tool != "" {
		e["tool"] = tool
	}
	s.Bus.Broadcast(e)
}

func orIdle(state string) string {
	if state == "" {
		return "idle"
	}
	return state
}

// setAsking records whether a question only the terminal shows waits for an answer. Before the
// session is ready its questions are told as "attention" alone (see trust.go).
func (s *Service) setAsking(terminalID string, asking bool) {
	s.mu.Lock()
	k, l := s.liveOf(terminalID)
	if l == nil || !l.ready || l.asking == asking || publicID(k.session) == "" {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	quiet := false
	if asking && k.provider == "codex" {
		_, quiet = s.asksAbove(k, "")
	}
	s.mu.Lock()
	if k, l = s.liveOf(terminalID); l == nil || l.asking == asking {
		s.mu.Unlock()
		return
	}
	l.asking, l.askingQuietly = asking, quiet
	held := !asking && len(l.queue) > 0
	terminalID, cwd := l.terminalID, l.cwd
	s.mu.Unlock()
	s.publish(k, "", "")
	if asking && k.provider == "codex" && !quiet {
		// Codex has no hook to hold its approvals: without this they show only in its
		// terminal. The banner goes when the turn works again; phones are told too.
		s.Bus.Broadcast(Event{"type": "attention", "provider": k.provider, "sessionId": k.session, "cwd": cwd,
			"terminalId": terminalID, "reason": agentName[k.provider] + " aspetta un'autorizzazione nel terminale"})
	}
	if held {
		go s.flush(k)
	}
}

// cwdOf is the folder of a running session.
func (s *Service) cwdOf(k key) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.running[k]; l != nil {
		return l.cwd
	}
	return ""
}

// watchCodex follows a Codex terminal once it is ready: Codex has no hooks and does not write
// in its rollout that it waits for an approval, but it says so on its screen ("blocked").
func (s *Service) watchCodex(t *terminals.Terminal) {
	sub, stop := t.Hub.Subscribe()
	defer stop()
	var raw []byte
	state, lastChunk := "", time.Now()
	scr := screen.New(ScreenCols, ScreenRows)
	lastAsked, askedAt := "", time.Time{}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case chunk, ok := <-sub.C:
			if !ok {
				return
			}
			scr.Write(chunk)
			raw = append(raw, chunk...)
			if st := codexState(raw); st != "" {
				state = st
			}
			// Only the end is kept: a mark may come split between two chunks.
			if len(raw) > 256 {
				raw = append([]byte(nil), raw[len(raw)-256:]...)
			}
			lastChunk = time.Now()
		case <-tick.C:
			quiet := time.Since(lastChunk) >= 400*time.Millisecond
			if quiet || state != "blocked" {
				s.setAsking(t.ID, state == "blocked")
			}
			switch {
			case state != "blocked":
				if lastAsked != "" {
					lastAsked = ""
					s.dropQuestions(t.ID)
				}
			case quiet:
				// The menu goes in the chat, to be answered there. One just answered may
				// still be on screen for a moment: it is not asked again at once.
				k, ready, chat := s.terminalState(t.ID, key{})
				p := screen.Find(scr)
				if !chat || !ready || publicID(k.session) == "" || p == nil || len(p.Options) < 2 {
					continue
				}
				if pk := p.Key(); pk != lastAsked || (!s.hasQuestion(t.ID) && time.Since(askedAt) > 3*time.Second) {
					lastAsked, askedAt = pk, time.Now()
					p.Approval = true
					if above, quiet := s.asksAbove(k, ""); above {
						go s.promptAbove(t, k, s.keepPrompt(t, k, s.cwdOf(k), p), p, quiet)
						continue
					}
					s.askPrompt(t, k, s.cwdOf(k), p)
				}
			}
		case <-t.Hub.Done():
			return
		}
	}
}
