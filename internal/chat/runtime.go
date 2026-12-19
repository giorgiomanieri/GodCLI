// Package chat lets the interface talk to the real Claude and Codex CLIs: a
// message typed in the chat is pasted into the session's terminal, the
// transcript the CLI writes comes back as live messages, and Claude's hooks
// turn its permission prompts, questions and plans into cards.
package chat

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// ReadyTimeout is how long a new terminal may take to say it is ready before
// the interface is asked to show it.
const ReadyTimeout = 12 * time.Second

type key struct{ provider, session string }

type live struct {
	terminalID string
	ready      bool
	queue      []string
	path       string
}

// Service is the chat runtime.
type Service struct {
	Bus         *Bus
	Permissions *Permissions

	cat   *catalog.Catalog
	terms *terminals.Manager
	// hookURL, hookToken and settings are what each Claude terminal is started with.
	hookURL, hookToken, settings string

	mu         sync.Mutex
	running    map[key]*live
	byTerminal map[string]key
	totals     map[key]int
}

// Config is what New needs.
type Config struct {
	Catalog   *catalog.Catalog
	Terminals *terminals.Manager
	// HookURL is the server's own address (http://127.0.0.1:port), HookToken the secret the hook sends back.
	HookURL, HookToken string
	// ClaudeSettings is the settings file with GodCLI's hooks, passed to claude --settings.
	ClaudeSettings string
}

// New returns a Service.
func New(cfg Config) *Service {
	return &Service{
		Bus: NewBus(), Permissions: NewPermissions(),
		cat: cfg.Catalog, terms: cfg.Terminals,
		hookURL: cfg.HookURL, hookToken: cfg.HookToken, settings: cfg.ClaudeSettings,
		running: map[key]*live{}, byTerminal: map[string]key{}, totals: map[key]int{},
	}
}

// HookToken is the secret the hook routes require.
func (s *Service) HookToken() string { return s.hookToken }

// Send delivers text to a session, starting its CLI if it is not running.
// With no sessionID it starts a new Claude session and returns its id.
func (s *Service) Send(ctx context.Context, provider, sessionID, cwd, text string) (string, string, error) {
	text = sanitize(text)
	if text == "" {
		return "", "", errors.New("empty message")
	}
	if provider != "claude" && provider != "codex" {
		return "", "", fmt.Errorf("unknown provider %q", provider)
	}
	if sessionID == "" && provider == "codex" {
		return "", "", errors.New("a new Codex session starts from its terminal for now")
	}

	s.mu.Lock()
	k := key{provider, sessionID}
	l := s.running[k]
	if l != nil {
		if t, err := s.terms.Get(l.terminalID); err != nil || exited(t) {
			delete(s.running, k)
			delete(s.byTerminal, l.terminalID)
			l = nil
		}
	}
	if l != nil {
		if l.ready {
			s.mu.Unlock()
			return sessionID, l.terminalID, s.paste(l.terminalID, text)
		}
		l.queue = append(l.queue, text)
		s.mu.Unlock()
		return sessionID, l.terminalID, nil
	}
	s.mu.Unlock()

	terminalID := terminals.NewID()
	req := terminals.Request{ID: terminalID, Kind: terminals.Kind(provider), Dir: cwd, Cols: 120, Rows: 40,
		Env: HookEnv(s.hookURL, s.hookToken, terminalID)}
	if sessionID == "" {
		sessionID = newUUID()
		req.NewSessionID = sessionID
	} else {
		req.Resume = sessionID
	}
	if provider == "claude" {
		req.Settings = s.settings
	}
	k = key{provider, sessionID}
	// Registered before the start: Claude's first hook can come before Start returns.
	l = &live{terminalID: terminalID, queue: []string{text}}
	s.mu.Lock()
	s.running[k] = l
	s.byTerminal[terminalID] = k
	s.mu.Unlock()
	term, err := s.terms.Start(req)
	if err != nil {
		s.mu.Lock()
		delete(s.running, k)
		delete(s.byTerminal, terminalID)
		s.mu.Unlock()
		return "", "", err
	}
	s.Bus.Broadcast(Event{"type": "session_started", "provider": provider, "sessionId": sessionID, "terminalId": term.ID})

	// Codex has no hooks: it is ready when its screen has been quiet a moment.
	// Claude is ready at its SessionStart hook; until then it may be asking
	// something only the terminal can answer (trusting a new folder, a login),
	// and a paste would answer it, so the interface is told to show the terminal.
	go func() {
		if provider == "codex" {
			waitQuiet(term, 1500*time.Millisecond, ReadyTimeout)
			s.markReady(k)
			return
		}
		time.Sleep(ReadyTimeout)
		s.mu.Lock()
		waiting := s.running[k] != nil && !s.running[k].ready
		s.mu.Unlock()
		if waiting && !exited(term) {
			s.Bus.Broadcast(Event{"type": "attention", "provider": provider, "sessionId": sessionID, "terminalId": term.ID,
				"reason": "Claude aspetta una risposta nel terminale"})
		}
	}()
	return sessionID, term.ID, nil
}

// Interrupt stops the current turn (Esc in the CLI).
func (s *Service) Interrupt(provider, sessionID string) error {
	s.mu.Lock()
	l := s.running[key{provider, sessionID}]
	s.mu.Unlock()
	if l == nil {
		return errors.New("the session is not running in GodCLI")
	}
	t, err := s.terms.Get(l.terminalID)
	if err != nil {
		return err
	}
	_, err = t.Write([]byte{0x1b})
	return err
}

// TerminalOf returns the terminal running a session, if any.
func (s *Service) TerminalOf(provider, sessionID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.running[key{provider, sessionID}]; l != nil {
		return l.terminalID
	}
	return ""
}

func (s *Service) markReady(k key) {
	s.mu.Lock()
	l := s.running[k]
	if l == nil || l.ready {
		s.mu.Unlock()
		return
	}
	l.ready = true
	queue := l.queue
	l.queue = nil
	id := l.terminalID
	s.mu.Unlock()
	for _, text := range queue {
		_ = s.paste(id, text)
		time.Sleep(300 * time.Millisecond)
	}
}

// paste types text into the CLI as one bracketed paste, then Enter.
func (s *Service) paste(terminalID, text string) error {
	t, err := s.terms.Get(terminalID)
	if err != nil {
		return err
	}
	if _, err := t.Write([]byte("\x1b[200~" + text + "\x1b[201~")); err != nil {
		return err
	}
	time.Sleep(80 * time.Millisecond)
	_, err = t.Write([]byte("\r"))
	return err
}

// HandleHook takes a hook call from a GodCLI terminal and returns what the hook prints.
func (s *Service) HandleHook(ctx context.Context, event string, input map[string]any) []byte {
	terminalID, _ := input["godcli_terminal_id"].(string)
	claudeID, _ := input["session_id"].(string)
	transcriptPath, _ := input["transcript_path"].(string)

	s.mu.Lock()
	k, known := s.byTerminal[terminalID]
	if known && claudeID != "" && claudeID != k.session {
		// After /clear Claude goes on with a new id in the same terminal.
		l := s.running[k]
		delete(s.running, k)
		k = key{k.provider, claudeID}
		s.running[k] = l
		s.byTerminal[terminalID] = k
		go s.Bus.Broadcast(Event{"type": "session_started", "provider": k.provider, "sessionId": k.session, "terminalId": terminalID})
	}
	if known && transcriptPath != "" {
		if l := s.running[k]; l != nil && l.path != transcriptPath {
			l.path = transcriptPath
			go s.cat.IndexFile(context.Background(), transcriptPath)
		}
	}
	s.mu.Unlock()
	if !known {
		return nil
	}

	activity := func(state, tool string) {
		e := Event{"type": "activity", "provider": k.provider, "sessionId": k.session, "state": state}
		if tool != "" {
			e["tool"] = tool
		}
		s.Bus.Broadcast(e)
	}
	tool, _ := input["tool_name"].(string)
	switch event {
	case "SessionStart":
		go func() {
			time.Sleep(400 * time.Millisecond)
			s.markReady(k)
		}()
	case "UserPromptSubmit":
		activity("working", "")
	case "PreToolUse":
		activity("working", tool)
	case "PostToolUse", "PostToolUseFailure":
		activity("working", "")
	case "Stop", "StopFailure", "SessionEnd":
		activity("idle", "")
	case "PermissionRequest":
		return s.holdPermission(ctx, k, input, activity)
	}
	return nil
}

func (s *Service) holdPermission(ctx context.Context, k key, input map[string]any, activity func(string, string)) []byte {
	tool, _ := input["tool_name"].(string)
	in, _ := json.Marshal(input["tool_input"])
	var sugg json.RawMessage
	if v, ok := input["permission_suggestions"]; ok {
		sugg, _ = json.Marshal(v)
	}
	req, answer := s.Permissions.Open(PermissionRequest{Provider: k.provider, SessionID: k.session, ToolName: tool, Input: in, Suggestions: sugg})
	defer s.Permissions.Close(req.ID)
	s.Bus.Broadcast(Event{"type": "permission", "request": req})
	activity("waiting", tool)
	select {
	case d := <-answer:
		s.Bus.Broadcast(Event{"type": "permission_resolved", "id": req.ID, "provider": k.provider, "sessionId": k.session})
		activity("working", "")
		if d == nil {
			return nil
		}
		out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": d}})
		return out
	case <-ctx.Done():
		// Answered in the terminal, or Claude gave up.
		s.Bus.Broadcast(Event{"type": "permission_resolved", "id": req.ID, "provider": k.provider, "sessionId": k.session})
		return nil
	}
}

// Run sends new transcript messages to the clients showing a session, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(400 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.pollTranscripts(ctx)
		}
	}
}

func (s *Service) pollTranscripts(ctx context.Context) {
	watched := s.Bus.Watched()
	for pair := range watched {
		k := key{pair[0], pair[1]}
		s.mu.Lock()
		path := ""
		if l := s.running[k]; l != nil {
			path = l.path
		}
		last, seen := s.totals[k]
		s.mu.Unlock()
		if path == "" {
			path = s.cat.Path(ctx, k.provider, k.session)
		}
		if path == "" {
			continue
		}
		total, err := s.cat.Total(path, k.provider, k.session)
		if err != nil {
			continue
		}
		s.mu.Lock()
		s.totals[k] = total
		s.mu.Unlock()
		if !seen || total == last {
			continue
		}
		// A couple more than the new ones: a tool result fills in the call shown before.
		n := total - last + 2
		if n > 50 || n < 1 {
			n = 50
		}
		page, err := s.cat.Tail(path, k.provider, k.session, n)
		if err != nil {
			continue
		}
		s.Bus.ToWatchers(k.provider, k.session, Event{"type": "messages", "provider": k.provider, "sessionId": k.session, "messages": page.Messages, "total": page.Total})
	}
	// Forget totals of sessions no one shows any more.
	s.mu.Lock()
	for k := range s.totals {
		if !watched[[2]string{k.provider, k.session}] {
			delete(s.totals, k)
		}
	}
	s.mu.Unlock()
}

// HookSettings is the claude --settings file content that routes Claude's hooks to "godcli hook".
func HookSettings(exe string) []byte {
	command := `"` + strings.ReplaceAll(exe, "\\", "/") + `" hook`
	entry := func(timeout int, async bool) []any {
		h := map[string]any{"type": "command", "command": command, "timeout": timeout}
		if async {
			h["async"] = true
		}
		return []any{map[string]any{"hooks": []any{h}}}
	}
	hooks := map[string]any{
		"PermissionRequest":  entry(86400, false),
		"SessionStart":       entry(5, false),
		"Notification":       entry(10, true),
		"UserPromptSubmit":   entry(5, true),
		"PreToolUse":         entry(5, true),
		"PostToolUse":        entry(5, true),
		"PostToolUseFailure": entry(5, true),
		"Stop":               entry(5, true),
		"StopFailure":        entry(5, true),
		"SessionEnd":         entry(5, true),
	}
	out, _ := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	return out
}

// HookEnv is the environment of a terminal started by GodCLI.
func HookEnv(url, token, terminalID string) []string {
	return []string{hookcli.EnvURL + "=" + url, hookcli.EnvToken + "=" + token, hookcli.EnvTerminalID + "=" + terminalID}
}

// Control characters other than tab and newline would act as keys in the CLI.
var unsafeControl = regexp.MustCompile("[\\x00-\\x08\\x0b-\\x1f\\x7f]")

func sanitize(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.TrimSpace(unsafeControl.ReplaceAllString(text, ""))
}

func exited(t *terminals.Terminal) bool {
	done, _ := t.Exited()
	return done
}

func waitQuiet(t *terminals.Terminal, quiet, max time.Duration) {
	sub, stop := t.Hub.Subscribe()
	defer stop()
	deadline := time.After(max)
	timer := time.NewTimer(quiet)
	seen := false
	for {
		select {
		case _, ok := <-sub.C:
			if !ok {
				return
			}
			seen = true
			timer.Reset(quiet)
		case <-timer.C:
			if seen {
				return
			}
			timer.Reset(quiet)
		case <-deadline:
			return
		}
	}
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
