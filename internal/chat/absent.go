package chat

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Nobody may be at the computer when a session asks something. After absentAfter it goes on by
// itself: a question is postponed (later.go); a permission goes to the project's main session, if
// the user chose one, which has as long to decide; with none, or without its answer, it is
// refused, never granted, and the session is told to do the rest and report what it left out. A plan still waits: going on
// without its approval would be what the person asked to prevent.

const (
	absentAfter = 5 * time.Minute
	// absentOffFile in the data folder turns this off.
	absentOffFile = "wait-for-answers"
)

const absentPermission = "The user is away and did not answer this permission request in time, so it was NOT approved and nothing ran. " +
	"This is not a judgment on the command. Do not wait, do not ask for it again now, and do not get the same effect another way to avoid the approval. " +
	"Go on with everything that needs no approval (for instance a new folder instead of deleting an old one, when the task allows it), " +
	"and at the end tell the user which step was left out and why."

const absentQuestion = "The user is away and has not answered yet. The question stays on their screen and the answer will reach you later as a message: do not ask it again. " +
	"Go on with what does not depend on it. For a choice that is easy to undo, take the option you would recommend and say so at the end; anything else waits for the answer."

// GoesOnAlone reports whether sessions go on when nobody answers (on unless turned off).
func (s *Service) GoesOnAlone() bool {
	if s.settings == "" {
		return true
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(s.settings), absentOffFile))
	return errors.Is(err, os.ErrNotExist)
}

// SetGoesOnAlone turns that on or off; a request already open keeps the wait it started with.
func (s *Service) SetGoesOnAlone(on bool) error {
	if s.settings == "" {
		return errors.New("no data folder")
	}
	p := filepath.Join(filepath.Dir(s.settings), absentOffFile)
	if !on {
		return os.WriteFile(p, []byte("on\n"), 0o600)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// answered waits for the answer to an open request; ok is false when ctx ended first.
func (s *Service) answered(done <-chan struct{}, req PermissionRequest, answer <-chan *Decision) (d *Decision, ok bool) {
	var late <-chan time.Time
	wait := s.absentAfter
	if wait == 0 {
		wait = absentAfter
	}
	if req.ToolName != "ExitPlanMode" && s.GoesOnAlone() {
		t := time.NewTimer(wait)
		defer t.Stop()
		late = t.C
	}
	select {
	case d = <-answer:
		return d, true
	case <-done:
		return nil, false
	case <-late:
	}
	if req.ToolName != "AskUserQuestion" && s.Delegate != nil && s.Permissions.delegate(req.ID) && s.Delegate(req) {
		// The card stays: the user may still answer first.
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case d = <-answer:
			return d, true
		case <-done:
			return nil, false
		case <-t.C:
		}
	}
	if req.ToolName == "AskUserQuestion" && req.Provider == "claude" {
		d = &Decision{Behavior: "deny", Message: absentQuestion}
		if s.Permissions.postpone(req.Provider, req.SessionID, d) > 0 {
			s.Bus.Broadcast(Event{"type": "permission_later", "provider": req.Provider, "sessionId": req.SessionID})
		}
	} else {
		s.Permissions.Answer(req.ID, &Decision{Behavior: "deny", Message: absentPermission})
	}
	// An answer given at the very last moment is in the channel instead, and counts.
	select {
	case d = <-answer:
		return d, true
	case <-done:
		return nil, false
	}
}
