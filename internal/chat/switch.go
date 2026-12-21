package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// handoff is the text a new session starts with after an agent switch.
type handoff struct {
	text    string
	from    key
	created time.Time
}

// Link is a session a conversation continued from, or in.
type Link struct {
	Provider  string `json:"provider"`
	SessionID string `json:"sessionId"`
	Reason    string `json:"reason"`
	At        int64  `json:"at"`
}

// ErrBusy means the session is in the middle of a turn.
var ErrBusy = errors.New("the session is working: wait for it to finish or stop it")

var agentName = map[string]string{"claude": "Claude", "codex": "Codex", "cursor": "Cursor", "opencode": "OpenCode", "ollama": "Ollama", "api": "API"}

func (s *Service) setState(k key, state string) {
	s.mu.Lock()
	if l := s.running[k]; l != nil {
		l.state = state
	}
	s.mu.Unlock()
}

// Busy: the session is in the middle of a turn (its agent may be writing files).
func (s *Service) Busy(provider, sessionID string) bool { return s.busy(key{provider, sessionID}) }

func (s *Service) busy(k key) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns[k] != nil {
		return true
	}
	l := s.running[k]
	return l != nil && (l.state == "working" || l.state == "waiting")
}

// endTurn hands the agent's last message to whoever waits for the turn to end.
func (s *Service) endTurn(k key, message string) {
	defer s.restartIfAsked(k)
	s.mu.Lock()
	waiters := s.turnEnd[k]
	delete(s.turnEnd, k)
	s.mu.Unlock()
	for _, w := range waiters {
		select {
		case w <- message:
		default:
		}
	}
}

func (s *Service) waitTurn(k key) (chan string, func()) {
	ch := make(chan string, 1)
	s.mu.Lock()
	s.turnEnd[k] = append(s.turnEnd[k], ch)
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		list := s.turnEnd[k]
		for i, c := range list {
			if c == ch {
				s.turnEnd[k] = append(list[:i:i], list[i+1:]...)
				break
			}
		}
		if len(s.turnEnd[k]) == 0 {
			delete(s.turnEnd, k)
		}
	}
}

// Clear empties Claude's context: /clear in its terminal. The new session id
// arrives with Claude's next hook (see HandleHook).
func (s *Service) Clear(ctx context.Context, provider, sessionID, cwd string) error {
	if provider != "claude" {
		return errors.New("only Claude can clear its context")
	}
	if !validID(sessionID) {
		return errors.New("invalid session id")
	}
	k := key{provider, sessionID}
	if s.busy(k) {
		return ErrBusy
	}
	s.mu.Lock()
	l := s.running[k]
	s.mu.Unlock()
	if l != nil && l.ready {
		return s.paste(l.terminalID, "/clear")
	}
	// Not running in GodCLI (or still starting): the session is resumed in its
	// folder and /clear goes in as soon as Claude is ready, like a message.
	if cwd == "" {
		return errors.New("la cartella della sessione non è nota: riaprila dalla barra laterale e riprova")
	}
	_, _, err := s.deliver(ctx, SendRequest{Provider: provider, SessionID: sessionID, Cwd: cwd}, "/clear")
	return err
}

// HandoffPrompt is what the old agent is asked to write.
const HandoffPrompt = `Scrivi un passaggio di consegne per un altro agente che continuerà questo lavoro al posto tuo, nella stessa cartella. Includi: l'obiettivo, cosa è stato fatto (file toccati), lo stato attuale (cosa funziona, cosa no, test), le decisioni prese e perché, i prossimi passi concreti e le insidie. Scrivi solo il passaggio di consegne, in Markdown, senza usare strumenti.`

// Switch prepares the move of a conversation to the other agent and returns
// the handoff the new session will start with. In "handoff" mode the current
// agent writes it (this waits for its turn to end); in "transcript" mode the
// new agent is told to read the old transcript.
func (s *Service) Switch(ctx context.Context, provider, sessionID, cwd, to, mode string) (string, string, error) {
	if agentName[to] == "" || agentName[provider] == "" {
		return "", "", errors.New("unknown agent")
	}
	if !validID(sessionID) {
		return "", "", errors.New("invalid session id")
	}
	from := key{provider, sessionID}
	var text string
	switch mode {
	case "transcript":
		path := s.cat.Path(ctx, provider, sessionID)
		if path == "" {
			return "", "", errors.New("the transcript of this session was not found")
		}
		text = fmt.Sprintf("Continui una conversazione iniziata con %s, che non può più rispondere. "+
			"Leggi la sua trascrizione (JSONL, parti dalla fine) in %s per capire l'obiettivo, cosa è stato fatto e cosa resta, poi rispondi al messaggio che segue.",
			agentName[provider], path)
	case "handoff":
		if s.busy(from) {
			return "", "", ErrBusy
		}
		done, cancel := s.waitTurn(from)
		defer cancel()
		id, _, err := s.Send(ctx, SendRequest{Provider: provider, SessionID: sessionID, Cwd: cwd, Text: HandoffPrompt})
		if err != nil {
			return "", "", err
		}
		if id != sessionID {
			return "", "", errors.New("the session changed while writing the handoff")
		}
		select {
		case msg := <-done:
			if msg == "" {
				return "", "", errors.New("the agent ended without writing a handoff: try the transcript mode")
			}
			text = fmt.Sprintf("Passaggio di consegne da %s (sessione %s):\n\n%s", agentName[provider], sessionID, msg)
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(15 * time.Minute):
			return "", "", errors.New("the handoff took too long")
		}
	case "haiku":
		// Haiku writes it from the transcript; the old session does nothing.
		if s.busy(from) {
			return "", "", ErrBusy
		}
		path := s.cat.Path(ctx, provider, sessionID)
		if path == "" {
			return "", "", errors.New("the transcript of this session was not found")
		}
		conv, err := conversationForHandoff(path, provider, sessionID)
		if err != nil {
			return "", "", err
		}
		if strings.TrimSpace(conv) == "" {
			return "", "", errors.New("the conversation is empty: there is nothing to hand off")
		}
		write := s.handoffWriter
		if write == nil {
			write = haikuHandoff
		}
		msg, err := write(ctx, cwd, conv)
		if err != nil {
			return "", "", err
		}
		if msg == "" {
			return "", "", errors.New("Haiku wrote an empty handoff")
		}
		text = fmt.Sprintf("Passaggio di consegne scritto da Haiku per la sessione %s di %s:\n\n%s", sessionID, agentName[provider], msg)
	default:
		return "", "", errors.New("unknown mode")
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	s.mu.Lock()
	for hid, h := range s.handoffs {
		if time.Since(h.created) > 24*time.Hour {
			delete(s.handoffs, hid)
		}
	}
	s.handoffs[id] = &handoff{text: text, from: from, created: time.Now()}
	s.mu.Unlock()
	return id, text, nil
}

func (s *Service) link(from, to key, reason string) {
	if s.db == nil || from == to {
		return
	}
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO session_links (from_provider, from_id, to_provider, to_id, reason, at) VALUES (?, ?, ?, ?, ?, ?)`,
		from.provider, from.session, to.provider, to.session, reason, time.Now().Unix())
}

// Links returns where a conversation came from and where it went on.
func (s *Service) Links(ctx context.Context, provider, sessionID string) (previous, next []Link, err error) {
	previous, next = []Link{}, []Link{}
	if s.db == nil {
		return
	}
	query := func(q string, out *[]Link) error {
		rows, err := s.db.QueryContext(ctx, q, provider, sessionID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l Link
			if err := rows.Scan(&l.Provider, &l.SessionID, &l.Reason, &l.At); err != nil {
				return err
			}
			*out = append(*out, l)
		}
		return rows.Err()
	}
	if err = query(`SELECT from_provider, from_id, reason, at FROM session_links WHERE to_provider = ? AND to_id = ? ORDER BY at`, &previous); err != nil {
		return
	}
	if err = query(`SELECT to_provider, to_id, reason, at FROM session_links WHERE from_provider = ? AND from_id = ? ORDER BY at`, &next); err != nil {
		return
	}
	for i := range next {
		next[i].SessionID = s.liveEnd(ctx, key{next[i].Provider, next[i].SessionID})
	}
	return
}

// liveEnd follows a session along its /clear and account links to the one the
// conversation goes on in now: the sessions in between are no longer listed,
// and resuming one would start a stale copy (in a folder the account may not trust).
// A fork or an edit is another conversation and stops the walk.
func (s *Service) liveEnd(ctx context.Context, k key) string {
	seen := map[key]bool{k: true}
	for range 20 {
		var next key
		err := s.db.QueryRowContext(ctx, `SELECT to_provider, to_id FROM session_links
			WHERE from_provider = ? AND from_id = ? AND reason IN ('clear', 'account') ORDER BY at DESC LIMIT 1`,
			k.provider, k.session).Scan(&next.provider, &next.session)
		if err != nil || seen[next] {
			break
		}
		seen[next], k = true, next
	}
	return k.session
}

// validID accepts session ids: letters, digits, dashes and underscores (OpenCode's "ses_...").
func validID(id string) bool {
	if len(id) == 0 || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}
