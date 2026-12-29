package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/buildcheck"
)

// LaunchRequest is what a Launcher is told about a CLI GodCLI is starting.
type LaunchRequest struct {
	Provider  string
	SessionID string // for a new Codex session, the pending id
	Resume    bool
	// Transcript is the session's file when it is known (a resume).
	Transcript string
	// CodeMode is the Code Mode chosen for a new Claude session (nil: the general choice).
	CodeMode *bool
	// Model is the model chosen in the interface ("" = the default).
	Model string
}

// Launch is how a CLI starts: its account and its settings.
type Launch struct {
	// Env is added to the terminal's environment (CLAUDE_CONFIG_DIR, CODEX_HOME).
	Env []string
	// SettingsEnv goes in the "env" of the --settings file of this launch only (Claude).
	SettingsEnv map[string]string
	// CodexHome is where a new Codex session writes its rollout ("" = the default).
	CodexHome string
	// Err stops the start, with what to tell the person.
	Err error
}

// Launcher decides the account and settings of each CLI start (the agents block).
type Launcher interface {
	Launch(ctx context.Context, r LaunchRequest) Launch
}

// Rehomer, when the Launcher is one, moves a session to another account
// before it goes on: a Claude session resumes with the active account.
type Rehomer interface {
	// RehomeTarget names the account to move the session to ("" = stay).
	RehomeTarget(ctx context.Context, provider, transcript string) string
	MoveSession(ctx context.Context, provider, transcript, to string) (string, error)
	// ReturnToOwner moves a transcript back to the folder of the account that
	// owns it (after Claude copied the session to another one).
	ReturnToOwner(ctx context.Context, provider, transcript string)
}

// carryOn moves what GodCLI keeps about a session to the id it goes on
// under after Claude copied it to another account (its title, favourite and
// archive state, Code Mode, work queue and scheduled messages), and puts the
// original back in the folder of the account that owns it.
func (s *Service) carryOn(old, now key) {
	ctx := context.Background()
	if s.db != nil {
		for _, q := range []string{
			"UPDATE OR IGNORE session_prefs SET session_id = ? WHERE provider = ? AND session_id = ?",
			"UPDATE OR IGNORE extras_queue SET session_id = ? WHERE provider = ? AND session_id = ?",
			"UPDATE OR IGNORE extras_scheduled SET session_id = ? WHERE provider = ? AND session_id = ?",
		} {
			_, _ = s.db.ExecContext(ctx, q, now.session, old.provider, old.session)
		}
		_, _ = s.db.ExecContext(ctx, "INSERT OR IGNORE INTO agentcfg_codemode (session_id, enabled, updated_at) SELECT ?, enabled, updated_at FROM agentcfg_codemode WHERE session_id = ?",
			now.session, old.session)
		// With no name of the user's own the copy would show the one Claude gives it,
		// "<last prompt> (Branch)", and the conversation would look lost.
		s.keepTitle(ctx, old, now)
	}
	if s.cat == nil {
		return
	}
	s.mu.Lock()
	rh, _ := s.launcher.(Rehomer)
	s.mu.Unlock()
	path := s.cat.Path(ctx, old.provider, old.session)
	if rh == nil || path == "" {
		return
	}
	// Claude still writes a last row or two at the old id: the original goes
	// back once it is done, and a row written after joins it.
	go func() {
		for _, wait := range []time.Duration{5 * time.Second, 30 * time.Second} {
			time.Sleep(wait)
			if _, err := os.Stat(path); err == nil {
				rh.ReturnToOwner(ctx, old.provider, path)
				_, _ = s.cat.Scan(ctx)
			}
		}
	}()
}

// keepTitle gives the session a conversation goes on in the icon of the old one and the name it
// was listed under: the user's, else the transcript's. What the user already chose for the new
// one stays.
func (s *Service) keepTitle(ctx context.Context, old, now key) {
	if s.db == nil {
		return
	}
	_, _ = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO row_icons (key, icon)
		SELECT 'session:' || ? || ':' || ?, icon FROM row_icons WHERE key = 'session:' || ? || ':' || ?`,
		now.provider, now.session, old.provider, old.session)
	for _, from := range []string{
		"session_prefs WHERE provider = ? AND session_id = ? AND title <> ''",
		"transcripts WHERE provider = ? AND session_id = ? AND subagent = 0 AND title <> '' ORDER BY last_ts DESC LIMIT 1",
	} {
		_, _ = s.db.ExecContext(ctx, "INSERT INTO session_prefs (provider, session_id, title) SELECT ?, ?, title FROM "+from+
			" ON CONFLICT (provider, session_id) DO UPDATE SET title = excluded.title WHERE session_prefs.title = ''",
			now.provider, now.session, old.provider, old.session)
	}
}

// rehome moves a session to the account its Launcher names before a message
// goes to it, closing its CLI first: the next start resumes it there.
func (s *Service) rehome(ctx context.Context, provider, sessionID string) {
	if provider != "claude" || s.cat == nil {
		return
	}
	s.mu.Lock()
	rh, _ := s.launcher.(Rehomer)
	s.mu.Unlock()
	if rh == nil {
		return
	}
	path := s.cat.Path(ctx, provider, sessionID)
	to := rh.RehomeTarget(ctx, provider, path)
	if to == "" || !s.Stop(provider, sessionID) {
		return
	}
	if _, err := rh.MoveSession(ctx, provider, path, to); err != nil {
		log.Printf("chat: session %s stays in its account: %v", sessionID, err)
		return
	}
	_, _ = s.cat.Scan(ctx)
	s.Bus.Broadcast(Event{"type": "account", "provider": provider, "sessionId": sessionID, "account": to})
}

// TerminalEnv is the account environment of a CLI opened in a plain terminal:
// a resumed session runs in the account whose folder holds it, a new one in
// the active account, as when the chat starts it.
func (s *Service) TerminalEnv(ctx context.Context, provider, resume string) []string {
	if provider != "claude" && provider != "codex" {
		return nil
	}
	lr := LaunchRequest{Provider: provider, SessionID: resume, Resume: resume != ""}
	if lr.Resume && s.cat != nil {
		lr.Transcript = s.cat.Path(ctx, provider, resume)
	}
	l := s.launchFor(ctx, lr)
	env := l.Env
	// The terminal has no --settings of its own: what the chat passes there (Code Mode) goes in
	// the environment, so a session resumed in a terminal keeps the mode it was started in.
	keys := make([]string, 0, len(l.SettingsEnv))
	for k := range l.SettingsEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+l.SettingsEnv[k])
	}
	return env
}

// SetSystemPrompt installs what each Claude start adds to its system prompt
// (the work-queue rules); name is how the session is called ("" when it has no name of its own);
// f returns "" to add nothing.
func (s *Service) SetSystemPrompt(f func(cwd, sessionID, name string) string) {
	s.mu.Lock()
	s.systemPrompt = f
	s.mu.Unlock()
}

// SetCodexPrompt installs the developer instructions of a Codex session;
// sessionID is "" for a new one.
func (s *Service) SetCodexPrompt(f func(cwd, sessionID, name string) string) {
	s.mu.Lock()
	s.codexPrompt = f
	s.mu.Unlock()
}

// codexInstructions is what this Codex start adds ("" when none).
func (s *Service) codexInstructions(cwd, sessionID, name string) string {
	s.mu.Lock()
	f := s.codexPrompt
	s.mu.Unlock()
	if f == nil {
		return ""
	}
	if strings.HasPrefix(sessionID, pendingPrefix) {
		sessionID = ""
	}
	return f(cwd, sessionID, s.sessionName(sessionID, name))
}

// ownInstructions reports whether the Codex folder's config.toml sets developer
// instructions of its own, which ours would replace.
func ownInstructions(codexHome string) bool {
	data, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	return err == nil && ownInstructionsKey.Match(data)
}

// codexCompactTokens is where GodCLI has Codex compact a conversation: past 272,000 input
// tokens OpenAI bills the whole request at the long-context rate. Codex alone compacts at 90% of
// the model's window, 450,000 on the models with 500,000; it keeps that 90% where it is lower.
const codexCompactTokens = 272000

// codexCompact is the codex -c override for it: none when the Codex folder's config.toml has a
// threshold of its own.
func codexCompact(codexHome string) []string {
	if data, err := os.ReadFile(filepath.Join(codexHome, "config.toml")); err == nil && ownCompactKey.Match(data) {
		return nil
	}
	return []string{"model_auto_compact_token_limit=" + strconv.Itoa(codexCompactTokens)}
}

var ownCompactKey = regexp.MustCompile(`(?m)^[ \t]*model_auto_compact_token_limit[ \t]*=`)

// TerminalCodexConfig are the codex -c overrides of a session opened in a terminal; env is what
// TerminalEnv gave for it.
func (s *Service) TerminalCodexConfig(env []string) []string {
	home := s.codexHome
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && v != "" {
			home = v
		}
	}
	return codexCompact(home)
}

var ownInstructionsKey = regexp.MustCompile(`(?m)^[ \t]*developer_instructions[ \t]*=`)

// turnSystem is the text a per-turn agent's instructions get ("" when none).
func (s *Service) turnSystem(cwd, sessionID string) string {
	s.mu.Lock()
	f := s.systemPrompt
	s.mu.Unlock()
	if f == nil {
		return ""
	}
	text := f(cwd, sessionID, s.sessionName(sessionID, ""))
	if strings.Contains(text, "# Work queue") {
		text += " The other sessions' queues are the other .json files in the same folder: read them when the person asks about the project's queue."
	}
	return text
}

// systemPromptFile writes the text to add for this start and returns its path ("" when none).
func (s *Service) systemPromptFile(cwd, sessionID, name string) string {
	s.mu.Lock()
	f := s.systemPrompt
	s.mu.Unlock()
	if f == nil || s.settings == "" {
		return ""
	}
	text := f(cwd, sessionID, s.sessionName(sessionID, name))
	if rules := buildcheck.Rules(filepath.Dir(s.settings), cwd); rules != "" {
		if text != "" {
			text += "\n\n"
		}
		text += rules
	}
	if text == "" {
		return ""
	}
	dir := filepath.Join(filepath.Dir(s.settings), "prompts")
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(sessionID))
	path := filepath.Join(dir, hex.EncodeToString(sum[:8])+".md")
	if os.WriteFile(path, []byte(text), 0o600) != nil {
		return ""
	}
	return path
}

// sessionName is the name a session goes by: the one given at its start, else the title the user
// (or the session that created it) gave it; "" when it has none.
func (s *Service) sessionName(sessionID, given string) string {
	if given = strings.TrimSpace(given); given != "" || s.db == nil {
		return given
	}
	var title string
	_ = s.db.QueryRow("SELECT title FROM session_prefs WHERE session_id = ?", sessionID).Scan(&title)
	return strings.TrimSpace(title)
}

// SetLauncher installs the Launcher; nil starts every CLI with its defaults.
func (s *Service) SetLauncher(l Launcher) {
	s.mu.Lock()
	s.launcher = l
	s.mu.Unlock()
}

func (s *Service) launchFor(ctx context.Context, r LaunchRequest) Launch {
	s.mu.Lock()
	l := s.launcher
	s.mu.Unlock()
	if l == nil {
		return Launch{}
	}
	return l.Launch(ctx, r)
}

// settingsWith is a --settings file with GodCLI's hooks and env added; the
// plain hooks file when env is empty. One file per distinct env, next to it.
func (s *Service) settingsWith(env map[string]string) string {
	if len(env) == 0 || s.settings == "" {
		return s.settings
	}
	base, err := os.ReadFile(s.settings)
	if err != nil {
		return s.settings
	}
	var doc map[string]any
	if json.Unmarshal(base, &doc) != nil || doc == nil {
		doc = map[string]any{}
	}
	e := map[string]any{}
	keys := make([]string, 0, len(env))
	for k, v := range env {
		e[k] = v
		keys = append(keys, k+"="+v)
	}
	sort.Strings(keys)
	doc["env"] = e
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return s.settings
	}
	sum := sha256.Sum256(append(base, []byte(strings.Join(keys, "\n"))...))
	ext := filepath.Ext(s.settings)
	path := strings.TrimSuffix(s.settings, ext) + "-" + hex.EncodeToString(sum[:6]) + ext
	if cur, err := os.ReadFile(path); err == nil && string(cur) == string(out) {
		return path
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return s.settings
	}
	return path
}

// Restart closes the terminal of a session as soon as it is idle (now, or at
// the end of the running turn), so the next message starts the CLI again with
// the new settings. It returns true when it waits for the turn to end.
func (s *Service) Restart(provider, sessionID string) bool {
	s.mu.Lock()
	k := key{provider, sessionID}
	l := s.running[k]
	if l == nil {
		s.mu.Unlock()
		return false
	}
	if !l.ready || l.state == "working" || l.state == "waiting" {
		l.restart = true
		s.mu.Unlock()
		return true
	}
	s.closeLocked(k, l)
	s.mu.Unlock()
	return false
}

// Stop ends the CLI of a session now and waits (a few seconds at most) for it
// to exit, so its files can be moved. It refuses, returning false, while a
// turn runs or the CLI waits for an answer; a session not running is stopped.
func (s *Service) Stop(provider, sessionID string) bool {
	s.mu.Lock()
	k := key{provider, sessionID}
	l := s.running[k]
	if l == nil {
		s.mu.Unlock()
		return true
	}
	if l.ready && (l.state == "working" || l.state == "waiting") {
		s.mu.Unlock()
		return false
	}
	s.endLocked(k, l)
	return true
}

// End ends the CLI of a session now, even in the middle of a turn, for a session about to be
// deleted. It returns false when the CLI did not exit in time; a session not running is ended.
func (s *Service) End(provider, sessionID string) bool {
	s.mu.Lock()
	k := key{provider, sessionID}
	l := s.running[k]
	if l == nil {
		s.mu.Unlock()
		return true
	}
	return s.endLocked(k, l)
}

// endLocked forgets a running session, ends its CLI and waits a few seconds for it to exit; it
// reports whether it did. Called with s.mu held, which it releases.
func (s *Service) endLocked(k key, l *live) bool {
	delete(s.running, k)
	delete(s.byTerminal, l.terminalID)
	s.mu.Unlock()
	ended := true
	if t, err := s.terms.Get(l.terminalID); err == nil {
		_ = s.terms.Kill(l.terminalID)
		select {
		case <-t.Hub.Done():
		case <-time.After(5 * time.Second):
			ended = false
		}
	}
	s.Bus.Broadcast(Event{"type": "activity", "provider": k.provider, "sessionId": k.session, "state": "idle", "closed": true})
	return ended
}

// RestartAll does Restart for every running session of an agent; it returns how many wait.
func (s *Service) RestartAll(provider string) int {
	s.mu.Lock()
	var ids []string
	for k := range s.running {
		if k.provider == provider && !strings.HasPrefix(k.session, pendingPrefix) {
			ids = append(ids, k.session)
		}
	}
	s.mu.Unlock()
	waiting := 0
	for _, id := range ids {
		if s.Restart(provider, id) {
			waiting++
		}
	}
	return waiting
}

// closeLocked forgets a running session and ends its terminal (s.mu held).
func (s *Service) closeLocked(k key, l *live) {
	delete(s.running, k)
	delete(s.byTerminal, l.terminalID)
	id := l.terminalID
	go func() { _ = s.terms.Kill(id) }()
	go s.Bus.Broadcast(Event{"type": "activity", "provider": k.provider, "sessionId": k.session, "state": "idle", "closed": true})
}

// restartIfAsked closes a session whose restart waited for its turn to end.
func (s *Service) restartIfAsked(k key) {
	s.mu.Lock()
	if l := s.running[k]; l != nil && l.restart {
		s.closeLocked(k, l)
	}
	s.mu.Unlock()
}

// accountDir is the account folder an environment names ("" = the default).
func accountDir(env []string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok {
			return v
		}
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok {
			return v
		}
	}
	return ""
}

// RunningDirs are the account folders (CLAUDE_CONFIG_DIR / CODEX_HOME) of the
// sessions running now, "" for the default one.
func (s *Service) RunningDirs(provider string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k, l := range s.running {
		if k.provider == provider {
			out = append(out, l.accountDir)
		}
	}
	return out
}

// PermissionModes decides the permission mode of each Claude and Codex start
// (the composer's menu keeps them, see internal/composer).
type PermissionModes interface {
	// StartMode is the mode a start runs with ("" = the CLI's own settings).
	StartMode(ctx context.Context, provider, sessionID string, resume bool) string
	// Started records the mode a new session runs with, so a resume keeps it.
	Started(ctx context.Context, provider, sessionID, mode string)
}

// SetPermissionModes installs what decides the permission mode of each start.
func (s *Service) SetPermissionModes(p PermissionModes) {
	s.mu.Lock()
	s.modes = p
	s.mu.Unlock()
}

// startMode is the permission mode of a start ("" without a chooser).
func (s *Service) startMode(ctx context.Context, provider, sessionID string, resume bool) string {
	s.mu.Lock()
	p := s.modes
	s.mu.Unlock()
	if p == nil || (provider != "claude" && provider != "codex") {
		return ""
	}
	return p.StartMode(ctx, provider, sessionID, resume)
}

// startedMode records the mode a new session started with.
func (s *Service) startedMode(provider, sessionID, mode string) {
	s.mu.Lock()
	p := s.modes
	s.mu.Unlock()
	if p != nil && mode != "" && !strings.HasPrefix(sessionID, pendingPrefix) {
		p.Started(context.Background(), provider, sessionID, mode)
	}
}

// RunningMode is the permission mode the running CLI of a session was started
// with ("" = its own settings); ok is false when it does not run.
func (s *Service) RunningMode(provider, sessionID string) (mode string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.running[key{provider, sessionID}]
	if l == nil {
		return "", false
	}
	return l.permissionMode, true
}
