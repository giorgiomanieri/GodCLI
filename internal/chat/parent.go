package chat

import (
	"context"
	"encoding/json"
	"regexp"
	"time"

	"github.com/giorgiomanieri/godcli/internal/screen"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// The permission requests of a nested session go at once to the session it is nested under. When
// that one runs without confirmations it answers in the person's place: they are asked only if it
// does not in absentAfter, or cannot be reached. Otherwise both are asked, and the first answer
// counts. Questions and plans are always the person's.

const answerTool = "mcp__godcli-sessions__answer_permission"

// asksAbove reports whether a request goes to the session above, and whether that one alone is asked.
func (s *Service) asksAbove(k key, tool string) (above, quiet bool) {
	if s.db == nil || s.Delegate == nil || tool == "AskUserQuestion" || tool == "ExitPlanMode" {
		return false, false
	}
	ctx := context.Background()
	var p key
	if s.db.QueryRowContext(ctx, "SELECT parent_provider, parent_session_id FROM more_nested_sessions WHERE provider = ? AND session_id = ?",
		k.provider, k.session).Scan(&p.provider, &p.session) != nil || p == k {
		return false, false
	}
	mode, running := s.RunningMode(p.provider, p.session)
	if !running {
		mode = s.startMode(ctx, p.provider, p.session, true)
	}
	return true, mode == "bypassPermissions"
}

// openRequest opens a request and tells who is to answer it.
func (s *Service) openRequest(k key, req PermissionRequest) (PermissionRequest, <-chan *Decision) {
	req.Delegated, req.Quiet = s.asksAbove(k, req.ToolName)
	req, answer := s.Permissions.Open(req)
	if !req.Quiet {
		s.Bus.Broadcast(Event{"type": "permission", "request": req})
	}
	s.publish(k, "", req.ToolName)
	return req, answer
}

// answeredAbove hands a request over. While the session above alone is asked it waits for it;
// decided is false when the person's turn has come.
func (s *Service) answeredAbove(done <-chan struct{}, req PermissionRequest, answer <-chan *Decision, wait time.Duration) (d *Decision, ok, decided bool) {
	if !req.Quiet {
		go func() {
			if !s.Delegate(req) {
				s.reveal(req, false)
			}
		}()
		return nil, false, false
	}
	handed := make(chan bool, 1)
	go func() { handed <- s.Delegate(req) }()
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case d = <-answer:
			return d, true, true
		case <-done:
			return nil, false, true
		case sent := <-handed:
			if sent {
				continue
			}
			s.reveal(req, false)
		case <-t.C:
			s.reveal(req, true)
		}
		return nil, false, false
	}
}

// reveal asks the person. "again" marks a card already shown, that only changes its note.
func (s *Service) reveal(req PermissionRequest, delegated bool) {
	now, ok := s.Permissions.reveal(req.ID, delegated)
	if !ok {
		return
	}
	e := Event{"type": "permission", "request": now}
	if !req.Quiet {
		e["again"] = true
	}
	s.Bus.Broadcast(e)
	s.publish(key{req.Provider, req.SessionID}, "", req.ToolName)
}

var (
	yesOption = regexp.MustCompile(`(?i)^yes\b`)
	noOption  = regexp.MustCompile(`(?i)^no\b`)
)

// optionLike is the first option of a menu that matches, -1 with none.
func optionLike(p *screen.Prompt, re *regexp.Regexp) int {
	for i, o := range p.Options {
		if re.MatchString(o.Label) {
			return i
		}
	}
	return -1
}

// promptAbove does the same for an approval Codex asks on its screen. The answer is given there,
// only while the same menu is shown (AnswerQuestion).
func (s *Service) promptAbove(t *terminals.Terminal, k key, q *termQuestion, p *screen.Prompt, quiet bool) {
	yes, no := optionLike(p, yesOption), optionLike(p, noOption)
	if !quiet {
		s.showPrompt(k, q)
	}
	show := func() {
		if !quiet || !s.asksStill(q.id) {
			return
		}
		quiet = false
		s.mu.Lock()
		if _, l := s.liveOf(t.ID); l != nil {
			l.askingQuietly = false
		}
		s.mu.Unlock()
		s.publish(k, "", "")
		s.showPrompt(k, q)
	}
	if yes < 0 || no < 0 {
		show()
		return
	}
	in, _ := json.Marshal(map[string]any{"question": p.Title, "screen": p.Lines, "allow chooses": p.Options[yes].Label,
		"note": "read from Codex's terminal: refuse if the command looks cut"})
	// Never a card of its own: the person gets the one of the terminal's question.
	req, answer := s.Permissions.Open(PermissionRequest{Provider: k.provider, SessionID: k.session, ToolName: "Codex approval", Input: in, Delegated: true, Quiet: true})
	defer s.Permissions.Close(req.ID)
	handed := make(chan bool, 1)
	go func() { handed <- s.Delegate(req) }()
	wait := s.absentAfter
	if wait == 0 {
		wait = absentAfter
	}
	late := time.NewTimer(wait)
	defer late.Stop()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case d := <-answer:
			choice := no
			if d != nil && d.Behavior == "allow" {
				choice = yes
			}
			if err := s.AnswerQuestion(q.id, Answer{Choice: &choice}); err != nil {
				return // answered meanwhile, or no longer on screen: asked again if it still is
			}
			if choice == no && d != nil {
				// Codex ends its turn on a refusal: the reason starts the next one.
				_, _, _ = s.Send(context.Background(), SendRequest{Provider: k.provider, SessionID: k.session, Cwd: q.folder,
					Text: "[Message from GodCLI's permission requests, not typed by the user]\n" + d.Message + "\nGo on with everything else, and at the end say what was left out."})
			}
			return
		case sent := <-handed:
			if !sent {
				show()
				return
			}
		case <-late.C:
			show()
		case <-tick.C:
			if !s.asksStill(q.id) {
				return
			}
		case <-t.Hub.Done():
			return
		}
	}
}

func (s *Service) asksStill(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.questions[id] != nil
}
