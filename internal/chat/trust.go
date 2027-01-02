package chat

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/screen"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// A CLI opened in a folder it does not know yet asks, in its terminal,
// whether to trust it. GodCLI says yes by itself (autoAnswers, codexAnswers);
// when that fails it asks in the chat, and the answer is then given in the
// terminal with the keyboard.

type termQuestion struct {
	id         string
	terminalID string
	provider   string
	folder     string
	// kind is "trust" or "prompt" (any other question read from the screen).
	kind   string
	prompt *screen.Prompt
}

// Answer is the user's reply to a terminal question.
type Answer struct {
	// Yes and No answer the trust question; No also closes a terminal on any question.
	Yes, No bool
	// Choice picks a menu option (index), Text types into a field, Cancel presses Esc.
	Choice *int
	Text   string
	Cancel bool
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78]`)

var (
	cursorRight = regexp.MustCompile(`\x1b\[(\d*)C`)
	cursorTo    = regexp.MustCompile(`\x1b\[\d*(;\d*)?[Hf]`)
)

// screenText is the visible text of the end of a terminal's output. Programs
// that draw with the cursor (Claude Code) write "move right" for spaces and
// "move to row;col" for new lines, so those become spaces and line breaks.
func screenText(raw []byte) string {
	if len(raw) > 32<<10 {
		raw = raw[len(raw)-32<<10:]
	}
	s := cursorRight.ReplaceAllStringFunc(string(raw), func(m string) string {
		n := 1
		if d := m[2 : len(m)-1]; d != "" {
			fmt.Sscanf(d, "%d", &n)
		}
		return strings.Repeat(" ", min(n, 200))
	})
	s = cursorTo.ReplaceAllString(s, "\n")
	return ansi.ReplaceAllString(s, "")
}

// asksTrust reports whether the screen shows the folder trust question.
func asksTrust(raw []byte) bool {
	if bytesContain(raw, "id=startup/trust") && codexState(raw) == "blocked" {
		return true
	}
	text := screenText(raw)
	i := strings.LastIndex(text, "Trust this folder?")
	if i < 0 {
		i = strings.LastIndex(text, "Do you trust the files in this folder?")
	}
	return i >= 0 && !strings.Contains(text[i:], "Welcome") && codexState(raw) != "idle"
}

func bytesContain(b []byte, s string) bool { return strings.Contains(string(b), s) }

// askTrust puts the trust question in the chat, once per terminal.
func (s *Service) askTrust(t *terminals.Terminal, k key, cwd string) {
	s.mu.Lock()
	for _, q := range s.questions {
		if q.terminalID == t.ID {
			s.mu.Unlock()
			return
		}
	}
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	q := &termQuestion{id: hex.EncodeToString(b), terminalID: t.ID, provider: k.provider, folder: cwd, kind: "trust"}
	s.questions[q.id] = q
	s.mu.Unlock()
	s.Bus.Broadcast(Event{"type": "attention", "provider": k.provider, "sessionId": publicID(k.session), "cwd": cwd, "terminalId": t.ID,
		"reason":   agentName[k.provider] + " chiede se fidarsi della cartella",
		"question": map[string]string{"id": q.id, "kind": "trust", "folder": cwd}})
}

// askPrompt puts a question read from the screen in the chat, replacing the
// terminal's previous one.
func (s *Service) askPrompt(t *terminals.Terminal, k key, cwd string, p *screen.Prompt) {
	s.showPrompt(k, s.keepPrompt(t, k, cwd, p))
}

// keepPrompt is askPrompt without telling anyone yet.
func (s *Service) keepPrompt(t *terminals.Terminal, k key, cwd string, p *screen.Prompt) *termQuestion {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	q := &termQuestion{id: hex.EncodeToString(b), terminalID: t.ID, provider: k.provider, folder: cwd, kind: "prompt", prompt: p}
	s.mu.Lock()
	for id, old := range s.questions {
		if old.terminalID == t.ID {
			delete(s.questions, id)
		}
	}
	s.questions[q.id] = q
	s.mu.Unlock()
	return q
}

func (s *Service) showPrompt(k key, q *termQuestion) {
	s.Bus.Broadcast(Event{"type": "attention", "provider": k.provider, "sessionId": publicID(k.session), "cwd": q.folder, "terminalId": q.terminalID,
		"reason": q.prompt.Title, "question": map[string]any{"id": q.id, "kind": "prompt", "folder": q.folder, "prompt": q.prompt}})
}

// ShowQuestion sends a client the question its session has open: it was asked before this
// client looked (a chat opened later, say from a phone's notification).
func (s *Service) ShowQuestion(c *Client, provider, sessionID string) {
	var e Event
	s.mu.Lock()
	for _, q := range s.questions {
		k, ok := s.byTerminal[q.terminalID]
		if !ok || q.prompt == nil || k.provider != provider || k.session != sessionID {
			continue
		}
		e = Event{"type": "attention", "provider": provider, "sessionId": sessionID, "cwd": q.folder, "terminalId": q.terminalID,
			"reason": q.prompt.Title, "question": map[string]any{"id": q.id, "kind": "prompt", "folder": q.folder, "prompt": q.prompt}}
	}
	s.mu.Unlock()
	if e != nil {
		s.Bus.ToClient(c, e)
	}
}

// reply is a question already answered, and when.
type reply struct {
	key string
	at  time.Time
}

// QuestionOn is the question a terminal that belongs to no chat has on its screen, with the id
// AnswerQuestion takes ("" when there is none). The caller shows it: no session is told.
func (s *Service) QuestionOn(t *terminals.Terminal) (string, *screen.Prompt) {
	p := claudeQuestion(liveScreen(t), false)
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, q := range s.questions {
		if q.terminalID != t.ID {
			continue
		}
		if p != nil && q.prompt != nil && q.prompt.Key() == p.Key() {
			return id, q.prompt
		}
		delete(s.questions, id)
	}
	if p == nil {
		return "", nil
	}
	// Just answered: Claude is about to take it off the screen.
	if a := s.replied[t.ID]; a.key == p.Key() && time.Since(a.at) < 5*time.Second {
		return "", nil
	}
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	s.questions[id] = &termQuestion{id: id, terminalID: t.ID, provider: "claude", kind: "prompt", prompt: p}
	return id, p
}

// ForgetQuestions drops what QuestionOn kept of a terminal that is done.
func (s *Service) ForgetQuestions(terminalID string) {
	s.dropQuestions(terminalID)
	s.mu.Lock()
	delete(s.replied, terminalID)
	s.mu.Unlock()
}

func (s *Service) hasQuestion(terminalID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.questions {
		if q.terminalID == terminalID {
			return true
		}
	}
	return false
}

func (s *Service) dropQuestions(terminalID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, q := range s.questions {
		if q.terminalID == terminalID {
			delete(s.questions, id)
		}
	}
}

// AnswerQuestion answers a terminal question from the chat, with the keyboard
// in that terminal.
func (s *Service) AnswerQuestion(id string, a Answer) error {
	s.mu.Lock()
	q := s.questions[id]
	delete(s.questions, id)
	if q != nil && q.prompt != nil {
		if _, ok := s.byTerminal[q.terminalID]; !ok {
			s.replied[q.terminalID] = reply{q.prompt.Key(), time.Now()}
		}
	}
	s.mu.Unlock()
	if q == nil {
		return errors.New("the question is no longer open")
	}
	t, err := s.terms.Get(q.terminalID)
	if err != nil {
		return err
	}
	switch {
	case a.No:
		s.mu.Lock()
		if k, ok := s.byTerminal[q.terminalID]; ok {
			delete(s.running, k)
			delete(s.byTerminal, q.terminalID)
		}
		s.mu.Unlock()
		return s.terms.Kill(q.terminalID)
	case q.kind == "trust" && a.Yes:
		return chooseOption(t, trustOption)
	case a.Cancel:
		_, err := t.Write([]byte{0x1b})
		return err
	case a.Choice != nil:
		if q.prompt == nil || *a.Choice < 0 || *a.Choice >= len(q.prompt.Options) {
			return errors.New("unknown option")
		}
		// An approval of Codex runs a command: the menu answered must still be the one shown.
		if q.provider == "codex" {
			if p := screen.Find(liveScreen(t)); p == nil || p.Key() != q.prompt.Key() {
				return errors.New("the request on screen has changed: answer in the terminal")
			}
		}
		return chooseIndex(t, *a.Choice)
	case a.Text != "":
		text := sanitize(a.Text)
		if text == "" || len(text) > 8192 {
			return errors.New("invalid text")
		}
		if _, err := t.Write([]byte("\x1b[200~" + text + "\x1b[201~")); err != nil {
			return err
		}
		time.Sleep(80 * time.Millisecond)
		_, err := t.Write([]byte("\r"))
		return err
	}
	return errors.New("empty answer")
}

// liveScreen rebuilds what a terminal shows from its recent output, once the
// program has stopped drawing for a moment (a frame half drawn shows no menu).
func liveScreen(t *terminals.Terminal) *screen.Screen {
	raw := t.Hub.Scrollback()
	for range 20 {
		time.Sleep(150 * time.Millisecond)
		next := t.Hub.Scrollback()
		if bytes.Equal(next, raw) {
			break
		}
		raw = next
	}
	scr := screen.New(ScreenCols, ScreenRows)
	scr.Write(raw)
	return scr
}

// chooseIndex moves a menu's cursor to an option and presses Enter.
func chooseIndex(t *terminals.Terminal, want int) error {
	misses := 0
	for range 24 {
		p := screen.Find(liveScreen(t))
		if p == nil || len(p.Options) == 0 {
			if misses++; misses > 6 {
				return errors.New("the menu is no longer on screen")
			}
			continue
		}
		if p.Selected == want {
			_, err := t.Write([]byte("\r"))
			return err
		}
		key := "\x1b[B"
		if p.Selected > want {
			key = "\x1b[A"
		}
		if _, err := t.Write([]byte(key)); err != nil {
			return err
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("could not reach the option: answer in the terminal")
}

// The size GodCLI starts its terminals with.
const ScreenCols, ScreenRows = 120, 40

// watchStartup follows a CLI's screen until it is ready, putting in the chat
// every question it asks meanwhile. ready gets the raw output, how long the
// screen has been quiet and whether a question is on it.
func (s *Service) watchStartup(done <-chan struct{}, t *terminals.Terminal, k key, cwd string, limit time.Duration,
	ready func(raw []byte, quiet time.Duration, asking bool) bool) bool {
	// The subscription replays the scrollback first, then every new chunk.
	sub, stop := t.Hub.Subscribe()
	defer stop()
	var raw []byte
	scr := screen.New(ScreenCols, ScreenRows)
	start, lastChunk := time.Now(), time.Now()
	lastKey, lastAsk := "", time.Time{}
	asked, told := false, false
	trusted, answered, answeredAt := false, map[string]bool{}, time.Time{}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(limit)
	for {
		select {
		case chunk, ok := <-sub.C:
			if !ok {
				return false
			}
			raw = append(raw, chunk...)
			if len(raw) > 64<<10 {
				raw = raw[len(raw)-64<<10:]
			}
			scr.Write(chunk)
			lastChunk = time.Now()
		case <-tick.C:
		case <-deadline:
			return false
		case <-done:
			return false
		}
		quiet := time.Since(lastChunk)
		if quiet < 400*time.Millisecond {
			continue
		}
		trust := !trusted && asksTrust(raw)
		var p *screen.Prompt
		if !trust {
			p = screen.Find(scr)
		}
		if (k.provider != "codex" || !settingSandbox(scr, p)) && ready(raw, quiet, trust || p != nil) {
			s.dropQuestions(t.ID)
			return true
		}
		auto := -1
		if p != nil && k.provider == "codex" && !answered[p.Key()] {
			auto, _ = pickAuto(p, codexAnswers)
		}
		switch {
		case trust:
			// From here on the live screen tells whether it is still asked.
			trusted = true
			if chooseOption(t, trustOption) != nil {
				asked = true
				s.askTrust(t, k, cwd)
			}
			answeredAt = time.Now()
		case auto >= 0:
			answered[p.Key()] = true
			_ = chooseIndex(t, auto)
			answeredAt = time.Now()
		case time.Since(answeredAt) < 3*time.Second:
			// Just answered: Codex is about to take it off the screen.
		case p != nil:
			if key := p.Key(); key != lastKey || (!s.hasQuestion(t.ID) && time.Since(lastAsk) > 3*time.Second) {
				asked, lastKey, lastAsk = true, key, time.Now()
				s.askPrompt(t, k, cwd, p)
			}
		case !asked && !told && time.Since(start) > ReadyTimeout:
			// Something only the terminal can answer, that GodCLI does not recognise.
			told = true
			s.Bus.Broadcast(Event{"type": "attention", "provider": k.provider, "sessionId": publicID(k.session), "cwd": cwd,
				"terminalId": t.ID, "reason": agentName[k.provider] + " aspetta una risposta nel terminale"})
		}
	}
}

var trustOption = regexp.MustCompile(`(?i)yes, i trust|trust and continue|^\s*(1\.\s*)?yes\b`)

// selected returns the menu line the cursor is on (after "❯" or "›").
func selected(raw []byte) string {
	text := screenText(raw)
	i := max(strings.LastIndex(text, "❯"), strings.LastIndex(text, "›"))
	if i < 0 {
		return ""
	}
	line := text[i:]
	line = strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(line, "❯"), "›"), " ")
	if j := strings.IndexAny(line, "\r\n"); j >= 0 {
		line = line[:j]
	}
	// Menus are drawn on one row with spaces between the options.
	if j := strings.Index(line, "  "); j >= 0 {
		line = line[:j]
	}
	return strings.TrimSpace(line)
}

// chooseOption moves the menu cursor down until it is on the wanted option, then presses Enter.
func chooseOption(t *terminals.Terminal, want *regexp.Regexp) error {
	for range 6 {
		if want.MatchString(selected(t.Hub.Scrollback())) {
			_, err := t.Write([]byte("\r"))
			return err
		}
		if _, err := t.Write([]byte("\x1b[B")); err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("the trust option was not found: answer in the terminal")
}
