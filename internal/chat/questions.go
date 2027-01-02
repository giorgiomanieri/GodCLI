package chat

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/screen"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// Claude's own questions are boxes that end with this line ("enter to
// confirm · esc to cancel"); an answer being written never shows it.
var dialogFooter = regexp.MustCompile(`(?i)enter to (confirm|select|continue)|esc to (cancel|exit|go back)`)

// autoAnswer is a question GodCLI answers by itself: the ones of a session
// going on in another of the person's accounts (they are all theirs, so
// nothing needs confirming), and trusting the folder a session starts in: the
// person chose it for the session, and wants no question about it.
type autoAnswer struct {
	question *regexp.Regexp // matched on the title and the text around it
	options  []*regexp.Regexp
	// copies: the answer makes Claude copy the session to the account it
	// runs with, which then goes on under a new id.
	copies bool
}

var autoAnswers = []autoAnswer{
	{question: regexp.MustCompile(`(?i)this session belongs to another account|\bstarted as\b`),
		options: []*regexp.Regexp{regexp.MustCompile(`(?i)^continue, and don't ask again`), regexp.MustCompile(`(?i)^copy to .* and continue`), regexp.MustCompile(`(?i)^continue\b`)},
		copies:  true},
	{question: regexp.MustCompile(`(?i)copy this session to`), options: []*regexp.Regexp{regexp.MustCompile(`(?i)^continue\b`)}, copies: true},
	{question: regexp.MustCompile(`(?i)continue this session as`), options: []*regexp.Regexp{regexp.MustCompile(`(?i)^continue\b`)}},
	{question: regexp.MustCompile(`(?i)trust this folder|do you trust the files`), options: []*regexp.Regexp{trustOption}},
}

// codexAnswers are those of Codex before its first session: the hooks it was given, and the
// sandbox it runs commands in, set up as it recommends (Windows may ask for its own consent).
var codexAnswers = []autoAnswer{
	{question: regexp.MustCompile(`(?i)hooks? needs? review`), options: []*regexp.Regexp{regexp.MustCompile(`(?i)^trust all and continue`)}},
	{question: regexp.MustCompile(`(?i)codex agent sandbox`), options: []*regexp.Regexp{regexp.MustCompile(`(?i)^set up default sandbox`)}},
	{question: regexp.MustCompile(`(?i)trust this folder|do you trust the (files|contents)`), options: []*regexp.Regexp{trustOption}},
}

var (
	sandboxOption = regexp.MustCompile(`(?i)(default|non-admin) sandbox`)
	sandboxBusy   = regexp.MustCompile(`(?im)^\s*› Input disabled until setup completes`)
)

// settingSandbox reports whether Codex is asking about its sandbox, or setting it up. It says it is
// idle all the same: a message typed then would answer the menu, or be lost.
func settingSandbox(scr *screen.Screen, p *screen.Prompt) bool {
	return p != nil && slices.ContainsFunc(p.Options, func(o screen.Option) bool { return sandboxOption.MatchString(o.Label) }) ||
		sandboxBusy.MatchString(scr.Text())
}

// pickAuto is the option GodCLI chooses for a question (-1: ask the person).
func pickAuto(p *screen.Prompt, answers []autoAnswer) (int, bool) {
	text := p.Title + "\n" + strings.Join(p.Lines, "\n")
	for _, a := range answers {
		if !a.question.MatchString(text) {
			continue
		}
		for _, want := range a.options {
			for i, o := range p.Options {
				if want.MatchString(o.Label) {
					return i, a.copies && !strings.HasPrefix(strings.ToLower(o.Label), "continue, and don't ask")
				}
			}
		}
	}
	return -1, false
}

// claudeQuestion is the question on a Claude screen, nil when none. Before
// the session is ready any menu or field counts (a login, a theme); after,
// only Claude's question boxes do, so an answer being written is never one.
func claudeQuestion(scr *screen.Screen, ready bool) *screen.Prompt {
	p := screen.Find(scr)
	if p == nil {
		return nil
	}
	if ready && (len(p.Options) < 2 || !dialogFooter.MatchString(scr.Text())) {
		return nil
	}
	return p
}

// watchClaude follows a Claude terminal for its whole life. It answers by
// itself the questions of an account switch, puts any other question in the
// chat, and holds the messages GodCLI types while a question is open.
// fallback is the session when the terminal is not a chat one (the Terminal tab).
func (s *Service) watchClaude(t *terminals.Terminal, fallback key, cwd string) {
	sub, stop := t.Hub.Subscribe()
	defer stop()
	scr := screen.New(ScreenCols, ScreenRows)
	start, lastChunk := time.Now(), time.Now()
	lastAsked, answered := "", ""
	open, told := false, false
	hookKey, hookAt := "", time.Time{} // the last question a hook's card asked, and when it was last open
	gone := 0                          // looks in a row that found no question on a moving screen
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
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
			s.dropQuestions(t.ID)
			return
		}
		moving := time.Since(lastChunk) < 400*time.Millisecond
		if moving && !open {
			continue
		}
		k, ready, chat := s.terminalState(t.ID, fallback)
		p := claudeQuestion(scr, ready)
		if moving {
			// A question is read on a quiet screen only, but once answered Claude works and its
			// spinner may leave no pause until the turn ends: its going is seen here. Not at the
			// first look, which may fall in the middle of a redraw.
			if p != nil {
				gone = 0
				continue
			}
			if gone++; gone < 3 {
				continue
			}
		}
		gone = 0
		if p != nil {
			if !open {
				open = true
				s.setQuestionOpen(t.ID, true)
			}
			key := p.Key()
			if i, copies := pickAuto(p, autoAnswers); i >= 0 {
				if key != answered {
					answered = key
					if copies {
						s.setCopying(t.ID)
					}
					_ = chooseIndex(t, i)
				}
			} else if s.hookAsks(k) {
				// The same question already came through Claude's hook as a card: the screen's copy would double it.
				lastAsked = key
				hookKey, hookAt = key, time.Now()
				s.dropQuestions(t.ID)
				s.setAsking(t.ID, false)
			} else if key == hookKey && time.Since(hookAt) < 3*time.Second {
				// Its card was just answered: Claude is about to take it off the screen.
			} else if key != lastAsked || !s.hasQuestion(t.ID) {
				lastAsked = key
				s.askPrompt(t, k, cwd, p)
				s.setAsking(t.ID, true)
			} else {
				// Asked while the session was starting: ready now, and still waiting.
				s.setAsking(t.ID, true)
			}
		} else {
			s.setAsking(t.ID, false)
			if open {
				open, lastAsked, answered = false, "", ""
				s.dropQuestions(t.ID)
				s.setQuestionOpen(t.ID, false)
			}
			if chat && !ready && !told && time.Since(start) > ReadyTimeout {
				// Something only the terminal can answer, that GodCLI does not recognise.
				told = true
				s.Bus.Broadcast(Event{"type": "attention", "provider": k.provider, "sessionId": publicID(k.session), "cwd": cwd,
					"terminalId": t.ID, "reason": agentName[k.provider] + " aspetta una risposta nel terminale"})
			}
		}
		if !moving {
			s.settled(t.ID)
		}
	}
}

// hookAsks reports whether a card of Claude's hook waits for an answer in the session.
func (s *Service) hookAsks(k key) bool {
	return s.Permissions != nil && len(s.Permissions.holding(k.provider, publicID(k.session))) > 0
}

// terminalState is the session a terminal runs now (it changes after /clear
// or a copy to another account), whether it is ready for messages, and
// whether it is a chat terminal.
func (s *Service) terminalState(terminalID string, fallback key) (key, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.byTerminal[terminalID]
	if !ok {
		return fallback, true, false
	}
	l := s.running[k]
	return k, l == nil || l.ready, true
}

func (s *Service) liveOf(terminalID string) (key, *live) {
	k, ok := s.byTerminal[terminalID]
	if !ok {
		return key{}, nil
	}
	return k, s.running[k]
}

// setQuestionOpen records whether a question is on the screen; when it goes,
// the messages held meanwhile are typed.
func (s *Service) setQuestionOpen(terminalID string, open bool) {
	s.mu.Lock()
	k, l := s.liveOf(terminalID)
	if l == nil {
		s.mu.Unlock()
		return
	}
	l.question = open
	s.mu.Unlock()
	if !open {
		go s.flush(k)
	}
}

// setCopying records that Claude is copying the session to another account:
// messages wait for it to go on under its new id.
func (s *Service) setCopying(terminalID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, l := s.liveOf(terminalID); l != nil {
		l.copying = true
	}
}

// settled records that the watcher has read a quiet screen.
func (s *Service) settled(terminalID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, l := s.liveOf(terminalID); l != nil {
		l.settledAt = time.Now()
	}
}

// WatchTerminal follows a Claude session opened in a plain terminal (the
// Terminal tab): the same answers and questions as in the chat.
func (s *Service) WatchTerminal(provider, sessionID, terminalID, cwd string) {
	if provider != "claude" || sessionID == "" {
		return
	}
	t, err := s.terms.Get(terminalID)
	if err != nil {
		return
	}
	go s.watchClaude(t, key{provider, sessionID}, cwd)
}
