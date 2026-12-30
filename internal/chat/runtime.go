// Package chat lets the interface talk to the real Claude and Codex CLIs: a
// message typed in the chat is pasted into the session's terminal, the
// transcript the CLI writes comes back as live messages, and Claude's hooks
// turn its permission prompts, questions and plans into cards.
package chat

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/giorgiomanieri/godcli/internal/rtk"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/coda"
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
	// state is the last activity: "working", "idle" or "waiting".
	state string
	// turn is what the turn itself does ("working", "idle"), whatever waits for the person;
	// asking: a question on its screen waits (waiting.go).
	turn   string
	asking bool
	// askingQuietly: the session above answers that in the person's place (parent.go).
	askingQuietly bool
	// background: the last turn ended with tasks still running (the Stop hook names them).
	background bool
	// cwd and started help find a new Codex session's rollout.
	cwd     string
	started time.Time
	// sent are the messages sent while it could not take them at once (activity.go).
	sent   []string
	sentAt []time.Time
	// codexOffset is how far the Codex rollout has been scanned for turn events.
	codexOffset int64
	// codexHome is where a new Codex session writes its rollout; accountDir the
	// account folder the CLI was started with ("" = the default).
	codexHome, accountDir string
	// restart closes the terminal at the end of the turn (new settings).
	restart bool
	// permissionMode is the mode the CLI was started with ("" = its own settings).
	permissionMode string
	// effort is the Claude effort the session runs at, as started or last set with /effort.
	effort string
	// question: a question is on the screen (messages wait); copying: Claude
	// is copying the session to the account it runs with (a new id follows);
	// settledAt: when the screen watcher last read a quiet screen.
	question, copying bool
	settledAt         time.Time
	// failure and failures are the error of the last turns and how many ended with it; stuck is
	// it once the session cannot go on; repairing: its rollout is being looked at (codexfail.go).
	failure, stuck string
	failures       int
	repairing      bool
}

// Service is the chat runtime.
type Service struct {
	Bus         *Bus
	Permissions *Permissions
	// Delegate asks the session this one is nested under to answer a request; false when it
	// cannot be reached (parent.go).
	Delegate func(PermissionRequest) bool
	// OnStuck hears of a session whose every turn fails, once (codexfail.go).
	OnStuck func(provider, sessionID, reason string)
	// absentAfter stands for the constant (absent.go) in tests.
	absentAfter time.Duration

	cat   *catalog.Catalog
	terms *terminals.Manager
	// hookURL, hookToken and settings are what each Claude terminal is started with.
	hookURL, hookToken, settings string

	db        *sql.DB
	codexHome string
	assetsDir string

	// stateMu orders the states told to the interfaces (waiting.go).
	stateMu sync.Mutex
	// pasteMu: one message typed into a CLI at a time.
	pasteMu sync.Mutex

	mu         sync.Mutex
	running    map[key]*live
	byTerminal map[string]key
	repairs    map[key]int
	totals     map[key]int
	// interruptSizes is each working Claude transcript's size at its last look (interrupt.go).
	// autoEffort rates prompts for the automatic effort (effortauto.go); nil uses Haiku.
	autoEffort AutoEffort
	// handoffWriter writes the "haiku" handoffs (handoffhaiku.go); nil uses Haiku.
	handoffWriter  HandoffWriter
	interruptSizes map[key]int64
	// turnEnd receives the agent's last message when its turn ends (handoffs wait on it).
	turnEnd   map[key][]chan string
	handoffs  map[string]*handoff
	questions map[string]*termQuestion
	// replied is the last question answered in a terminal outside the chats (see QuestionOn).
	replied  map[string]reply
	launcher Launcher
	// systemPrompt adds text to each Claude start's system prompt (the work-queue rules).
	systemPrompt func(cwd, sessionID, name string) string
	codexPrompt  func(cwd, sessionID, name string) string
	// turns are the Cursor and OpenCode sessions with a turn running (one process per turn).
	turns map[key]*turnProc
	// providers run the CLIs that take one process per turn (Cursor, OpenCode).
	providers map[string]TurnProvider
	// mcp adds GodCLI's sessions MCP server to each Claude and Codex start.
	mcp MCPLaunch
	// modes gives each Claude and Codex start its permission mode (nil: the CLI's own).
	modes PermissionModes
}

// Config is what New needs.
type Config struct {
	Catalog   *catalog.Catalog
	Terminals *terminals.Manager
	// HookURL is the server's own address (http://127.0.0.1:port), HookToken the secret the hook sends back.
	HookURL, HookToken string
	// ClaudeSettings is the settings file with GodCLI's hooks, passed to claude --settings.
	ClaudeSettings string
	// DB keeps the links between sessions (after /clear, after an agent switch).
	DB *sql.DB
	// CodexHome is where Codex writes its sessions; AssetsDir where uploaded attachments are.
	CodexHome, AssetsDir string
}

// New returns a Service.
func New(cfg Config) *Service {
	return &Service{
		Bus: NewBus(), Permissions: NewPermissions(),
		cat: cfg.Catalog, terms: cfg.Terminals,
		hookURL: cfg.HookURL, hookToken: cfg.HookToken, settings: cfg.ClaudeSettings,
		db: cfg.DB, codexHome: cfg.CodexHome, assetsDir: cfg.AssetsDir,
		running: map[key]*live{}, byTerminal: map[string]key{}, repairs: map[key]int{}, totals: map[key]int{},
		turnEnd: map[key][]chan string{}, handoffs: map[string]*handoff{}, questions: map[string]*termQuestion{}, replied: map[string]reply{},
		turns: map[key]*turnProc{}, providers: map[string]TurnProvider{},
	}
}

// HookURL is the server's own address on this computer.
func (s *Service) HookURL() string { return s.hookURL }

// HookToken is the secret the hook routes require.
func (s *Service) HookToken() string { return s.hookToken }

// SendRequest is a message for a session.
type SendRequest struct {
	Provider, SessionID, Cwd, Text string
	// Images are paths of uploaded attachments, images or other files (inside the assets folder).
	Images []string
	// Model and Effort apply when this send starts the CLI.
	Model, Effort string
	// EffortAuto has Haiku pick a Claude prompt's effort (Effort is then only the fallback).
	EffortAuto bool
	// SwitchModel moves a running Claude session to Model (the person picked it).
	SwitchModel bool
	// Lang is the interface's language ("it"), for what is written to be read there.
	Lang string
	// SwitchEffort does it for a running Codex session and Effort (effort.go).
	SwitchEffort bool
	// HandoffID puts a prepared handoff before the text and links the sessions.
	HandoffID string
	// Name is the display name of a session it starts (claude --name).
	Name string
	// CodeMode is the Code Mode of a new Claude session (nil: the general choice).
	CodeMode *bool
	// StartBudget bounds how long Send waits for a Codex CLI it starts to be ready
	// (0: as long as it takes). Past it Send returns ErrStarting, and the start
	// goes on: a caller with a deadline of its own (an MCP call) gets an answer.
	StartBudget time.Duration
	// OnStarted gets the id of a new session whose start outlived StartBudget, once it has one.
	OnStarted func(id string)
}

// Send delivers a message to a session, starting its CLI if it is not running.
// With no session id it starts a new session and returns its id.
func (s *Service) Send(ctx context.Context, r SendRequest) (string, string, error) {
	text := sanitize(r.Text)
	if text == "" && len(r.Images) == 0 {
		return "", "", errors.New("empty message")
	}
	tp := s.turnProvider(r.Provider)
	if r.Provider != "claude" && r.Provider != "codex" && tp == nil {
		return "", "", fmt.Errorf("unknown provider %q", r.Provider)
	}
	paths, err := s.imagePaths(r.Images)
	if err != nil {
		return "", "", err
	}
	text = withAttachments(text, paths)
	var ho *handoff
	if r.HandoffID != "" {
		s.mu.Lock()
		ho = s.handoffs[r.HandoffID]
		s.mu.Unlock()
		if ho == nil {
			return "", "", errors.New("the handoff is no longer available")
		}
		text = ho.text + "\n\n---\n\n" + text
	}

	var auto, why string
	if r.EffortAuto && r.Provider == "claude" && tp == nil {
		if auto, why = s.rateEffort(withWhyLang(ctx, r.Lang), sanitize(r.Text), s.raterAccount(ctx, r)); auto != "" {
			r.Effort = auto
		} else if r.SessionID != "" {
			r.Effort = "" // an approval or a failed rating keeps the level in use
		}
	}

	var id, term string
	if tp != nil {
		id, err = s.sendTurn(ctx, tp, r, text)
	} else {
		id, term, err = s.deliver(ctx, r, text)
	}
	if err == nil && (auto != "" || why != "") {
		// An empty effort with a why is a rating that failed: the interface says so.
		s.Bus.Broadcast(Event{"type": "effort", "provider": r.Provider, "sessionId": id, "effort": auto, "why": why})
	}
	if err == nil && ho != nil {
		s.mu.Lock()
		delete(s.handoffs, r.HandoffID)
		s.mu.Unlock()
		now := key{r.Provider, id}
		s.link(ho.from, now, "switch")
		s.takePlace(ho.from, now)
	}
	return id, term, err
}

func (s *Service) deliver(ctx context.Context, r SendRequest, text string) (string, string, error) {
	provider, sessionID := r.Provider, r.SessionID
	if sessionID != "" {
		s.rehome(ctx, provider, sessionID)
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
		// Another model picked for an idle Claude session: its CLI ends and the start
		// below resumes the conversation with --model. Typing /model would open a
		// confirmation in the terminal and save the model as the default of new sessions.
		// Another effort for an idle Codex session does the same.
		if switchesModel(provider, l, r) || restartsForEffort(provider, l, r) {
			if !s.endLocked(k, l) {
				return "", "", errors.New("the session did not close: the model and effort were not changed")
			}
			s.mu.Lock()
			l = nil
		}
		if l != nil {
			// An effort changed in the picker goes in first, as /effort.
			sw := effortSwitch(provider, l, r.Effort)
			l.remember(text)
			if l.ready {
				s.mu.Unlock()
				if sw != "" {
					s.switchEffort(l, sw)
				}
				if (provider == "claude" && (l.question || l.copying)) || (provider == "codex" && l.asking) {
					// A question is open: the message goes once it is answered. Typed into
					// it, the text would be lost and its Enter would answer for the person.
					s.mu.Lock()
					l.queue = append(l.queue, text)
					s.mu.Unlock()
					return sessionID, l.terminalID, nil
				}
				return sessionID, l.terminalID, s.paste(l.terminalID, text)
			}
			if sw != "" {
				l.queue = append(l.queue, sw)
				if sw != "/effort max" {
					path := claudeSettingsPath(l.accountDir)
					if before, err := os.ReadFile(path); err == nil {
						go keepEffortDefault(path, before, time.Minute)
					}
				}
			}
			l.queue = append(l.queue, text)
			s.mu.Unlock()
			return sessionID, l.terminalID, nil
		}
		s.mu.Unlock()
	}

	terminalID := terminals.NewID()
	req := terminals.Request{ID: terminalID, Kind: terminals.Kind(provider), Dir: r.Cwd, Cols: 120, Rows: 40,
		Model: r.Model, Effort: r.Effort, Env: HookEnv(s.hookURL, s.hookToken, terminalID)}
	switch {
	case sessionID != "":
		req.Resume = sessionID
	case provider == "claude":
		sessionID = newUUID()
		req.NewSessionID = sessionID
		req.Name = r.Name
	default:
		// Codex chooses its own id: the session is known by its terminal until its rollout appears.
		sessionID = pendingPrefix + terminalID
	}
	if req.Resume != "" && req.Model == "" {
		// Without one the CLI would start with its default: a session keeps the model it was on.
		req.Model = s.SessionModel(ctx, provider, sessionID)
		r.Model = req.Model
	}
	lr := LaunchRequest{Provider: provider, SessionID: sessionID, Resume: req.Resume != "", CodeMode: r.CodeMode, Model: r.Model}
	if lr.Resume {
		lr.Transcript = s.cat.Path(ctx, provider, sessionID)
	}
	launch := s.launchFor(ctx, lr)
	if launch.Err != nil {
		return "", "", launch.Err
	}
	req.Env = append(req.Env, launch.Env...)
	req.PermissionMode = s.startMode(ctx, provider, sessionID, lr.Resume)
	mcp := s.mcpLaunch()
	if provider == "claude" {
		req.Settings = s.settingsWith(launch.SettingsEnv)
		req.MCPConfig = mcp.ClaudeConfig
		req.SystemPromptFile = s.systemPromptFile(r.Cwd, sessionID, r.Name)
	} else {
		req.CodexConfig = append([]string(nil), mcp.CodexConfig...)
		// rtk's rewrite hook (internal/rtk), for the sessions started while it is on.
		// Added only while rtk is on: Codex asks to review a new hook once (/hooks).
		if exe, err := os.Executable(); err == nil && s.settings != "" && rtk.Enabled(filepath.Dir(s.settings)) && rtk.Installed(filepath.Dir(s.settings)) {
			req.CodexConfig = append(req.CodexConfig, rtk.CodexConfig(shellWord(exe), shellWord(filepath.Dir(s.settings))))
		}
	}
	codexHome := s.codexHome
	if launch.CodexHome != "" {
		codexHome = launch.CodexHome
	}
	if provider == "codex" && !ownInstructions(codexHome) {
		req.CodexInstructions = s.codexInstructions(r.Cwd, sessionID, r.Name)
	}
	k := key{provider, sessionID}
	// Registered before the start: Claude's first hook can come before Start returns.
	l := &live{terminalID: terminalID, queue: []string{text}, cwd: r.Cwd, started: time.Now(), codexHome: codexHome, accountDir: accountDir(launch.Env),
		permissionMode: req.PermissionMode, effort: req.Effort}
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

	if provider == "codex" {
		if r.SessionID != "" {
			// A resumed rollout is scanned for turns from its current end.
			if path := s.cat.Path(ctx, "codex", sessionID); path != "" {
				if info, err := os.Stat(path); err == nil {
					s.mu.Lock()
					l.path, l.codexOffset = path, info.Size()
					s.mu.Unlock()
				}
			}
		}
		// Codex says on its screen when it is ready, or blocked on a question only
		// the terminal can answer (trusting a folder, a login): then nothing is
		// pasted, since a paste with Enter would answer it.
		start := func(ctx context.Context) (string, error) {
			if !s.waitCodexReady(ctx, term, k, r.Cwd) {
				// The terminal stays for the user to answer; the next send starts afresh.
				s.mu.Lock()
				delete(s.running, k)
				delete(s.byTerminal, terminalID)
				s.mu.Unlock()
				if exited(term) {
					return "", errors.New("sessione annullata: Codex si è chiuso prima di partire")
				}
				return "", errors.New("Codex aspetta una risposta nel suo terminale: aprilo, rispondi e invia di nuovo")
			}
			s.markReady(k)
			go s.watchCodex(term)
			id := sessionID
			if r.SessionID == "" {
				var err error
				if id, err = s.discoverCodex(ctx, k, 25*time.Second); err != nil {
					return "", err
				}
				s.startedMode(provider, id, req.PermissionMode)
			}
			s.Bus.Broadcast(Event{"type": "session_started", "provider": provider, "sessionId": id, "terminalId": term.ID})
			return id, nil
		}
		// Codex may take its time (MCP servers to start, a question on its screen):
		// with a budget the caller is answered in time and the start goes on.
		id, err := withinBudget(ctx, r.StartBudget, start, r.OnStarted)
		if errors.Is(err, ErrStarting) && r.SessionID != "" {
			id = r.SessionID // a resumed session keeps the id it had
		}
		return id, term.ID, err
	}

	if !lr.Resume {
		s.startedMode(provider, sessionID, req.PermissionMode)
	}
	s.Bus.Broadcast(Event{"type": "session_started", "provider": provider, "sessionId": sessionID, "terminalId": term.ID})
	// Claude is ready at its SessionStart hook; until then it may be asking
	// something only the terminal can answer (trusting a new folder, a login),
	// and a paste would answer it, so the interface is told to show the terminal.
	go s.watchClaude(term, k, r.Cwd, lr.Resume)
	return sessionID, term.ID, nil
}

// SessionModel is the model that wrote a session's newest answer ("" when unknown).
func (s *Service) SessionModel(ctx context.Context, provider, sessionID string) string {
	if s.cat == nil || sessionID == "" || (provider != "claude" && provider != "codex") {
		return ""
	}
	session, err := s.cat.Session(ctx, provider, sessionID)
	if err != nil {
		return ""
	}
	return session.Model
}

// switchesModel: the message asks a running session for another model, and it can be
// closed for it now (a turn or a question is left to end first). s.mu held.
func switchesModel(provider string, l *live, r SendRequest) bool {
	return provider == "claude" && l != nil && r.SwitchModel && r.Model != "" &&
		l.ready && !l.question && !l.copying && l.state != "working" && l.state != "waiting"
}

// Interrupt stops the current turn (Esc in the CLI).
func (s *Service) Interrupt(provider, sessionID string) error {
	if s.interruptTurn(key{provider, sessionID}) {
		return nil
	}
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
	if _, err = t.Write([]byte{0x1b}); err != nil {
		return err
	}
	if provider == "claude" {
		// No Stop hook follows an interrupt: the turn ends here.
		s.markInterrupted(key{provider, sessionID})
	}
	return nil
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
	if l := s.running[k]; l != nil {
		l.ready = true
	}
	s.mu.Unlock()
	s.flush(k)
}

// flush types the messages waiting for a session. For Claude, once its screen has
// been read after now and shows no question (Claude may ask one, about the
// account, right as it says it is ready).
func (s *Service) flush(k key) {
	since := time.Now()
	for range 40 {
		s.mu.Lock()
		l := s.running[k]
		settled := l != nil && l.settledAt.After(since)
		s.mu.Unlock()
		if l == nil || settled || k.provider != "claude" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.mu.Lock()
	l := s.running[k]
	if l == nil || !l.ready || l.question || l.copying || (k.provider == "codex" && l.asking) || len(l.queue) == 0 {
		s.mu.Unlock()
		return
	}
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
	// One at a time: two messages arriving together would share one Enter.
	s.pasteMu.Lock()
	defer s.pasteMu.Unlock()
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
	if known && claudeID != "" && claudeID != k.session && validID(claudeID) {
		// After /clear Claude goes on with a new id in the same terminal.
		old := k
		l := s.running[k]
		delete(s.running, k)
		k = key{k.provider, claudeID}
		s.running[k] = l
		s.byTerminal[terminalID] = k
		if w := s.turnEnd[old]; w != nil {
			delete(s.turnEnd, old)
			s.turnEnd[k] = w
		}
		mode, reason := "", "clear"
		if l != nil {
			mode = l.permissionMode
			if l.copying {
				// Copied to the account it runs with: the conversation goes on here.
				l.copying, reason = false, "account"
			}
		}
		go func() {
			// The new id goes on in the mode the terminal runs with.
			s.startedMode(k.provider, k.session, mode)
			if reason == "account" {
				s.carryOn(old, k)
			} else {
				// After /clear it is the same session to the user, under the same name.
				s.keepTitle(context.Background(), old, k)
			}
			s.link(old, k, reason)
			s.Bus.Broadcast(Event{"type": "session_started", "provider": k.provider, "sessionId": k.session, "terminalId": terminalID,
				"previousSessionId": old.session, "reason": reason})
		}()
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

	activity := func(state, tool string) { s.publish(k, state, tool) }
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
		s.setBackground(k, event != "SessionEnd" && runningTasks(input))
		activity("idle", "")
		s.endTurnPlan(k, input)
		msg, _ := input["last_assistant_message"].(string)
		s.endTurn(k, msg)
	case "SubagentStart":
		return s.startAgent(k, input)
	case "SubagentStop":
		if id, _ := input["agent_id"].(string); id != "" {
			if cwd := s.hookProject(k, input); cwd != "" {
				coda.EndAgent(cwd, id)
			}
		}
	case "PermissionRequest":
		return s.holdPermission(ctx, k, input)
	}
	return nil
}

// runningTasks reports whether a Stop hook names background work still running
// (shells, subagents, monitors): the session is free, but not done.
func runningTasks(input map[string]any) bool {
	list, _ := input["background_tasks"].([]any)
	for _, item := range list {
		task, _ := item.(map[string]any)
		switch task["status"] {
		case "completed", "failed", "killed", "stopped":
		default:
			return true
		}
	}
	return false
}

func (s *Service) setBackground(k key, on bool) {
	s.mu.Lock()
	if l := s.running[k]; l != nil {
		l.background = on
	}
	s.mu.Unlock()
}

// endTurnPlan deletes the plan the turn kept (coda.TurnPlan) and tells the interfaces which
// steps it left undone: the bar above the composer goes, and the steps show under the answer.
func (s *Service) endTurnPlan(k key, input map[string]any) {
	cwd := s.hookProject(k, input)
	if cwd == "" {
		return
	}
	left := coda.EndTurn(cwd, k.session)
	s.Bus.Broadcast(Event{"type": "turn_plan", "provider": k.provider, "sessionId": k.session, "ended": true, "left": left})
}

// hookProject is the folder a session was started in, else the one its hook names.
func (s *Service) hookProject(k key, input map[string]any) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.running[k]; l != nil && l.cwd != "" {
		return l.cwd
	}
	cwd, _ := input["cwd"].(string)
	return cwd
}

// startAgent tells a subagent that is starting where to keep its steps (coda.AgentRules).
func (s *Service) startAgent(k key, input map[string]any) []byte {
	id, _ := input["agent_id"].(string)
	kind, _ := input["agent_type"].(string)
	cwd := s.hookProject(k, input)
	if cwd == "" {
		return nil
	}
	rules := coda.AgentRules(cwd, id, kind)
	if rules == "" {
		return nil
	}
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "SubagentStart", "additionalContext": rules}})
	return out
}

func (s *Service) holdPermission(ctx context.Context, k key, input map[string]any) []byte {
	tool, _ := input["tool_name"].(string)
	in, _ := json.Marshal(input["tool_input"])
	var sugg json.RawMessage
	if v, ok := input["permission_suggestions"]; ok {
		sugg, _ = json.Marshal(v)
	}
	if tool == answerTool {
		// Its server lets only the session above answer: asking here would hold two sessions.
		out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": Decision{Behavior: "allow"}}})
		return out
	}
	req, answer := s.openRequest(k, PermissionRequest{Provider: k.provider, SessionID: k.session, ToolName: tool, Input: in, Suggestions: sugg})
	defer s.Permissions.Close(req.ID)
	defer func() {
		// Answered here or in the terminal, or Claude gave up: the turn goes on as it was,
		// unless another question waits.
		s.Permissions.Close(req.ID)
		s.publish(k, "", "")
	}()
	d, ok := s.answered(ctx.Done(), req, answer)
	if ok {
		if s.Permissions.Close(req.ID) { // a postponed question stays on screen
			s.Bus.Broadcast(Event{"type": "permission_resolved", "id": req.ID, "provider": k.provider, "sessionId": k.session})
		}
		if d == nil {
			return nil
		}
		out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": d}})
		return out
	}
	// Answered in the terminal, or Claude gave up.
	if s.Permissions.Close(req.ID) {
		s.Bus.Broadcast(Event{"type": "permission_resolved", "id": req.ID, "provider": k.provider, "sessionId": k.session})
	}
	return nil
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
	s.scanCodexTurns(ctx)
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
		s.checkInterrupted(k, path)
		total, err := s.cat.Total(path, k.provider, k.session)
		if err != nil {
			continue
		}
		s.mu.Lock()
		s.totals[k] = total
		s.mu.Unlock()
		if seen && total == last {
			continue
		}
		// A couple more than the new ones: a tool result fills in the call shown before.
		n := total - last + 2
		if !seen {
			// Just watched (a tab shown, a socket back): rows written since the view loaded
			// its page would otherwise never come live. The view merges them by id.
			n = 8
		} else if n > 50 || n < 1 {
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
	for k := range s.interruptSizes {
		if !watched[[2]string{k.provider, k.session}] {
			delete(s.interruptSizes, k)
		}
	}
	s.mu.Unlock()
}

// HookSettings is the claude --settings file content that routes Claude's hooks to "godcli hook".
// With GodCLI's data folder, Bash commands also go to "godcli rtk-hook", which has rtk rewrite
// them into their short-output form when the user turned it on (internal/rtk), and the end of a
// turn to "godcli build-check", which checks the project's build unless the user turned that off
// (internal/buildcheck).
func HookSettings(exe string, dataDir ...string) []byte {
	command := hookCommand(exe)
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
		"SubagentStart":      entry(10, false),
		"SubagentStop":       entry(10, true),
		"Notification":       entry(10, true),
		"UserPromptSubmit":   entry(5, true),
		"PreToolUse":         entry(5, true),
		"PostToolUse":        entry(5, true),
		"PostToolUseFailure": entry(5, true),
		"Stop":               entry(5, true),
		"StopFailure":        entry(5, true),
		"SessionEnd":         entry(5, true),
	}
	if len(dataDir) > 0 && dataDir[0] != "" {
		c := map[string]any{"type": "command", "command": rtkHookCommand(exe, dataDir[0]), "timeout": rtk.Timeout}
		hooks["PreToolUse"] = append(hooks["PreToolUse"].([]any), map[string]any{"matcher": "Bash", "hooks": []any{c}})
		b := map[string]any{"type": "command", "command": shellWord(exe) + " build-check " + shellWord(dataDir[0]), "timeout": 300}
		hooks["Stop"] = append(hooks["Stop"].([]any), map[string]any{"hooks": []any{b}})
	}
	out, _ := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	return out
}

// rtkHookCommand runs "godcli rtk-hook <data dir>", written like hookCommand.
func rtkHookCommand(exe, dataDir string) string {
	return shellWord(exe) + " rtk-hook " + shellWord(dataDir)
}

// shellWord writes a path for Git Bash and PowerShell alike: bare, through its short 8.3 form
// when it holds spaces, quoted only when nothing else works.
func shellWord(p string) string {
	p = strings.ReplaceAll(shortPath(p), "\\", "/")
	if strings.ContainsAny(p, " \t\"'$&()|;<>`{}[]#!*?%") {
		return `"` + p + `"`
	}
	return p
}

// hookCommand runs "godcli hook" in the shell Claude Code uses for hooks: Git Bash, or
// PowerShell on a Windows without Git. PowerShell refuses a quoted program followed by
// arguments ("C:/x.exe" hook) and Bash refuses PowerShell's & "C:/x.exe", so the path is
// written unquoted, through its short 8.3 form when it holds spaces.
func hookCommand(exe string) string {
	p := strings.ReplaceAll(shortPath(exe), "\\", "/")
	if strings.ContainsAny(p, " \t\"'$&()|;<>`{}[]#!*?%") {
		return `"` + p + `" hook`
	}
	return p + " hook"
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
