package chat

import (
	"regexp"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/screen"
)

// accountQuestion matches the menu Claude shows when a message goes to a
// session started with another account (a session moved between accounts):
// it appears after the session is ready, so the startup watch misses it.
var accountQuestion = regexp.MustCompile(`This session belongs to another account|Continue this session as|Continuing this conversation in a new account`)

// accountPrompt is the account question on the screen, nil when none.
func accountPrompt(scr *screen.Screen) *screen.Prompt {
	if !accountQuestion.MatchString(strings.Join(scr.Lines(), "\n")) {
		return nil
	}
	p := screen.Find(scr)
	if p == nil || len(p.Options) < 2 {
		return nil
	}
	return p
}

// watchAccountQuestion follows a Claude terminal for a while after a message
// was typed into it, and puts the account question in the chat when Claude
// asks it; then it follows the question until it is answered.
func (s *Service) watchAccountQuestion(k key, terminalID, cwd string) {
	t, err := s.terms.Get(terminalID)
	if err != nil {
		return
	}
	sub, stop := t.Hub.Subscribe()
	defer stop()
	scr := screen.New(screenCols, screenRows)
	lastChunk := time.Now()
	lastKey := ""
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	// Without a question within this time, the message went through.
	deadline := time.Now().Add(45 * time.Second)
	for {
		select {
		case chunk, ok := <-sub.C:
			if !ok {
				return
			}
			scr.Write(chunk)
			lastChunk = time.Now()
			continue
		case <-tick.C:
		case <-t.Hub.Done():
			return
		}
		if time.Now().After(deadline) {
			if lastKey != "" {
				s.dropQuestions(terminalID)
			}
			return
		}
		if time.Since(lastChunk) < 400*time.Millisecond {
			continue
		}
		p := accountPrompt(scr)
		switch {
		case p != nil:
			if key := p.Key(); key != lastKey || !s.hasQuestion(terminalID) {
				lastKey = key
				s.askPrompt(t, k, cwd, p)
			}
			deadline = time.Now().Add(30 * time.Minute)
		case lastKey != "":
			// Answered: the next screen may ask again (a confirmation).
			s.dropQuestions(terminalID)
			lastKey = ""
			deadline = time.Now().Add(45 * time.Second)
		}
	}
}
