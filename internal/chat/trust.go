package chat

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// A CLI opened in a folder it does not know yet asks, in its terminal,
// whether to trust it. GodCLI recognises that question and asks it in the
// chat instead; the answer is then given in the terminal with the keyboard.

type termQuestion struct {
	id         string
	terminalID string
	provider   string
	folder     string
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
	q := &termQuestion{id: hex.EncodeToString(b), terminalID: t.ID, provider: k.provider, folder: cwd}
	s.questions[q.id] = q
	s.mu.Unlock()
	s.Bus.Broadcast(Event{"type": "attention", "provider": k.provider, "sessionId": publicID(k.session), "cwd": cwd, "terminalId": t.ID,
		"reason":   agentName[k.provider] + " chiede se fidarsi della cartella",
		"question": map[string]string{"id": q.id, "kind": "trust", "folder": cwd}})
}

// AnswerQuestion answers a terminal question from the chat. Trusting picks
// the trust option in the terminal's menu; refusing closes that terminal.
func (s *Service) AnswerQuestion(id string, yes bool) error {
	s.mu.Lock()
	q := s.questions[id]
	delete(s.questions, id)
	s.mu.Unlock()
	if q == nil {
		return errors.New("the question is no longer open")
	}
	t, err := s.terms.Get(q.terminalID)
	if err != nil {
		return err
	}
	if !yes {
		s.mu.Lock()
		if k, ok := s.byTerminal[q.terminalID]; ok {
			delete(s.running, k)
			delete(s.byTerminal, q.terminalID)
		}
		s.mu.Unlock()
		return s.terms.Kill(q.terminalID)
	}
	return chooseOption(t, trustOption)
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
