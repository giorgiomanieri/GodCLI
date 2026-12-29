package chat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// While Claude asks something with AskUserQuestion it reads nothing. When a message comes for it
// meanwhile, the question is postponed: Claude is told to go on without the answer, its card stays
// for the person, and what they answer reaches the session as a message, however late.

const postponedNote = "The user has not answered yet, and a message for you arrived meanwhile: you will read it next. " +
	"The question stays on the user's screen and the answer will reach you later as a message: do not ask it again and do not guess the answer. " +
	"Go on with what does not depend on it; when nothing else is left, end your turn."

// postponeSettle is how long the question takes to leave Claude's screen: what is typed before
// would land in it.
const postponeSettle = 700 * time.Millisecond

// PostponeQuestions frees a Claude session that waits on questions to the person, which stay open.
// False when it waits on nothing of the kind, or on something else too (a permission, a plan).
func (s *Service) PostponeQuestions(provider, sessionID string) bool {
	if provider != "claude" {
		return false
	}
	for _, r := range s.Permissions.holding(provider, sessionID) {
		if r.ToolName != "AskUserQuestion" {
			return false
		}
	}
	if s.Permissions.postpone(provider, sessionID, &Decision{Behavior: "deny", Message: postponedNote}) == 0 {
		return false
	}
	s.Bus.Broadcast(Event{"type": "permission_later", "provider": provider, "sessionId": sessionID})
	time.Sleep(postponeSettle)
	return true
}

// AnswerLater delivers the answer to a postponed question as a message ("" : closed without one).
// The question comes back if the message cannot be sent.
func (s *Service) AnswerLater(ctx context.Context, id, text string) error {
	req, ok := s.Permissions.Answer(id, nil)
	if !ok {
		return errors.New("the request is no longer open")
	}
	k := key{req.Provider, req.SessionID}
	if text != "" {
		cwd := s.cwdOf(k)
		if cwd == "" && s.cat != nil {
			if c, err := s.cat.Session(ctx, k.provider, k.session); err == nil {
				cwd = c.Cwd
			}
		}
		if _, _, err := s.Send(ctx, SendRequest{Provider: k.provider, SessionID: k.session, Cwd: cwd, Text: text}); err != nil {
			s.Permissions.restore(req)
			return err
		}
	}
	s.Bus.Broadcast(Event{"type": "permission_resolved", "id": req.ID, "provider": k.provider, "sessionId": k.session})
	s.publish(k, "", "")
	return nil
}

// LaterAnswer is the message that carries the answers to a postponed question, in the order they
// were asked.
func LaterAnswer(req PermissionRequest, updated json.RawMessage) string {
	var in struct {
		Answers map[string]string `json:"answers"`
	}
	var asked struct {
		Questions []struct {
			Question string `json:"question"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(updated, &in)
	_ = json.Unmarshal(req.Input, &asked)
	var b strings.Builder
	for _, q := range asked.Questions {
		if a := in.Answers[q.Question]; a != "" {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(transcript.AnswerPrefix + q.Question + "»:\n" + a)
		}
	}
	return b.String()
}
