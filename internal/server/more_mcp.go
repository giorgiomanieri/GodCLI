package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/giorgiomanieri/godcli/internal/llmapi"
	"github.com/giorgiomanieri/godcli/internal/localagent"
	"github.com/giorgiomanieri/godcli/internal/ollama"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/cloudrun"
	"github.com/giorgiomanieri/godcli/internal/extras"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
)

// The sessions MCP server ("godcli mcp-sessions", package mcpsessions) runs inside the
// terminals GodCLI starts and forwards each tool call here. Only programs on this
// computer holding the hook token get in; the phone tunnel never reaches /api/hooks.

const (
	mcpBodyLimit       = 1 << 20
	mcpMaxMessage      = 100_000
	mcpMaxListed       = 200
	mcpDefaultListed   = 100
	mcpMaxArchiveBatch = 50
	// mcpMaxDepth is how deep sessions nest: a top-level session has depth 0.
	mcpMaxDepth = 2
	// mcpMaxChildren bounds the sessions nested directly under one session.
	mcpMaxChildren = 20
	// mcpStartBudget bounds the wait for a Codex session to start, under the
	// minute an MCP call is given (mcpsessions.CallTimeout): past it the call
	// answers "starting" and the start goes on.
	mcpStartBudget = 45 * time.Second
)

// startingNote explains a "starting" answer to the agent that called.
const startingNote = "The agent is still starting: the message is delivered once it is ready, and the session shows up in list_sessions once it has an id. " +
	"If it waits for an answer in its terminal, the user sees it in GodCLI. Do not send the message again."

// queuedNote explains a "queued" answer to the agent that called.
const queuedNote = "The session is busy: the message waits in its queue and is delivered when its turn ends. Do not send it again."

// queueWait is what a queued message waits for.
type queueWait int

const (
	waitTurn    queueWait = iota // the end of the turn
	waitLimited                  // the end of the turn, but no longer than extras.AfterTurnLimit
	waitAnswer                   // what the person is asked
)

// limitedNote explains a "queued" answer to afterTurn.
const limitedNote = "The session is working: it reads the message when its turn ends, or in 2 minutes at most if the turn goes on. Do not send it again."

// answerNote explains a "queued" answer of a session that waits for the person.
const answerNote = "The session waits for the person: it reads the message as soon as they answer. Do not send it again."

// midTurnNote explains a "midTurn" answer.
const midTurnNote = "The session is working: the message went into its running turn, and it reads it at its next step. Do not send it again."

// takesMidTurn reports whether a session reads a message typed while it works. One that waits for
// the person does not (the text would land in the question), nor do the agents that run one
// process per turn.
func takesMidTurn(provider, state string) bool {
	return state == "working" && (provider == "claude" || provider == "codex")
}

// validModel accepts a model name: letters, digits and . _ - [ ] (as the terminals do).
func validModel(s string) bool {
	if len(s) > 80 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-[]", r)) {
			return false
		}
	}
	return true
}

// What the routes need of the chat service (an interface so tests need no CLI).
type sessionsChat interface {
	HookToken() string
	State(provider, sessionID string) string
	SessionOfTerminal(terminalID string) (provider, sessionID string, ok bool)
	Send(ctx context.Context, r chat.SendRequest) (string, string, error)
	// PostponeQuestions lets a session that asks the person something go on without the answer.
	PostponeQuestions(provider, sessionID string) bool
}

type mcpRoutes struct {
	chat sessionsChat
	cat  *catalog.Catalog
	db   *sql.DB
	// acfg reads the agents' MCP servers that local_agent lends to the local model.
	acfg *agentcfg.Service
	// termDir is the folder a GodCLI terminal runs in ("" when unknown).
	termDir func(terminalID string) string
	// queue holds a message for a session as wait says (nil: a busy session is refused).
	queue func(ctx context.Context, provider, sessionID, text string, wait queueWait) error
	// cloud runs commands in the project's cloud session (nil: not available).
	cloud *cloudrun.Service
	// permissions are the open requests, for the session above (parent_permission.go).
	permissions permissionBook
}

// registerSessionsMCP registers POST /api/hooks/mcp/{tool}.
func registerSessionsMCP(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.Chat == nil || d.Catalog == nil || d.DB == nil {
		return
	}
	m := &mcpRoutes{chat: d.Chat, cat: d.Catalog, db: d.DB, acfg: agentcfg.New(d.DB, d.DataDir), termDir: func(string) string { return "" }}
	if d.Terminals != nil {
		m.termDir = func(id string) string {
			t, err := d.Terminals.Get(id)
			if err != nil {
				return ""
			}
			return t.Dir
		}
	}
	if ex := d.extras; ex != nil && ex.messages != nil && d.Chat != nil && d.Ctx != nil {
		m.queue = func(ctx context.Context, provider, sessionID, text string, wait queueWait) error {
			var user int64
			if err := d.DB.QueryRowContext(ctx, "SELECT id FROM users ORDER BY id LIMIT 1").Scan(&user); err != nil {
				return err
			}
			k := extras.Key{Provider: provider, Session: sessionID}
			var err error
			switch wait {
			case waitAnswer:
				_, err = ex.messages.EnqueueAfterAnswer(ctx, user, k, text)
			case waitLimited:
				_, err = ex.messages.EnqueueLimited(ctx, user, k, text)
			default:
				_, err = ex.messages.Enqueue(ctx, user, k, text, nil)
			}
			return err
		}
	}
	m.cloud = registerCloudRuns(mux, a, d, m)
	m.permissions = d.Chat.Permissions
	d.Chat.OnStuck = func(provider, id, reason string) { m.tellStuck(context.Background(), provider, id, reason) }
	d.Chat.Delegate = func(req chat.PermissionRequest) bool { return m.delegate(context.Background(), req) }
	m.register(mux)
}

func (m *mcpRoutes) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/hooks/mcp/{tool}", m.serve)
}

type mcpError struct {
	status      int
	code, error string
}

func (e *mcpError) Error() string { return e.error }

func mcpErr(status int, code, msg string) *mcpError { return &mcpError{status, code, msg} }

func writeMCPError(w http.ResponseWriter, e *mcpError) {
	writeJSON(w, e.status, map[string]string{"error": e.error, "code": e.code})
}

// mcpCaller is the GodCLI terminal a call comes from, and the session it runs.
type mcpCaller struct {
	terminalID, provider, sessionID string
	known                           bool
	// label names a caller that is no session (GodCLI itself).
	label string
}

func (c mcpCaller) is(provider, id string) bool {
	return c.known && c.provider == provider && c.sessionID == id
}

type mcpTool func(ctx context.Context, c mcpCaller, args json.RawMessage) (any, *mcpError)

func (m *mcpRoutes) tools() map[string]mcpTool {
	return map[string]mcpTool{
		"list_projects":         m.listProjects,
		"list_sessions":         m.listSessions,
		"open_session":          m.openSession,
		"create_nested_session": m.createNested,
		"local_agent":           m.localAgent,
		"cloud_run":             m.cloudRun,
		"cloud_runs":            m.cloudRuns,
		"answer_permission":     m.answerPermissionTool,
		"rename_project":        m.renameProject,
		"archive_project":       m.archiveProject,
		"archive_sessions":      m.archiveSessions,
		"add_project":           m.addProject,
	}
}

func (m *mcpRoutes) serve(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get(hookcli.TokenHeader)
	want := m.chat.HookToken()
	if !isLoopback(r) || token == "" || want == "" || subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
		writeMCPError(w, mcpErr(http.StatusForbidden, "FORBIDDEN", "forbidden"))
		return
	}
	tool := m.tools()[r.PathValue("tool")]
	if tool == nil {
		writeMCPError(w, mcpErr(http.StatusNotFound, "UNKNOWN_TOOL", "unknown tool"))
		return
	}
	var body struct {
		TerminalID string          `json:"terminalId"`
		Arguments  json.RawMessage `json:"arguments"`
	}
	if !readJSON(w, r, &body, mcpBodyLimit) {
		return
	}
	c := mcpCaller{terminalID: body.TerminalID}
	if body.TerminalID != "" && len(body.TerminalID) <= 128 {
		c.provider, c.sessionID, c.known = m.chat.SessionOfTerminal(body.TerminalID)
	}
	out, e := tool(r.Context(), c, body.Arguments)
	if e != nil {
		writeMCPError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// decodeArgs reads a tool's arguments, refusing unknown fields.
func decodeArgs(raw json.RawMessage, v any) *mcpError {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return mcpErr(http.StatusBadRequest, "INVALID_ARGUMENTS", "invalid arguments: "+strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

var (
	mcpProviderRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	mcpSessionRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

func checkSessionRef(provider, id string) *mcpError {
	if !mcpProviderRE.MatchString(provider) {
		return mcpErr(http.StatusBadRequest, "INVALID_PROVIDER", "provider is missing or not valid")
	}
	if id != "" && (!mcpSessionRE.MatchString(id) || strings.Contains(id, "..")) {
		return mcpErr(http.StatusBadRequest, "INVALID_SESSION_ID", "sessionId is not valid")
	}
	return nil
}

func checkMessage(s string) (string, *mcpError) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", mcpErr(http.StatusBadRequest, "MESSAGE_REQUIRED", "message is required")
	}
	if utf8.RuneCountInString(s) > mcpMaxMessage {
		return "", mcpErr(http.StatusBadRequest, "MESSAGE_TOO_LONG", "message is too long")
	}
	return s, nil
}

// cleanFolder accepts only an absolute local path: no UNC or device path, no "..".
func cleanFolder(p string) (string, *mcpError) {
	bad := mcpErr(http.StatusBadRequest, "INVALID_PATH", "the folder must be an absolute local path")
	if p == "" || len(p) > 4096 || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) ||
		strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") || strings.HasPrefix(p, `\/`) || strings.HasPrefix(p, `/\`) {
		return "", bad
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", bad
		}
	}
	return filepath.Clean(p), nil
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// projectFolder is a folder a new session may start in: a project GodCLI knows that still exists.
func (m *mcpRoutes) projectFolder(ctx context.Context, p string) (string, *mcpError) {
	p, e := cleanFolder(p)
	if e != nil {
		return "", e
	}
	if !m.cat.KnownFolder(ctx, p) && !m.addedFolder(ctx, p) {
		return "", mcpErr(http.StatusNotFound, "PROJECT_NOT_FOUND", "no such project: use list_projects, or add_project if the user asked for it")
	}
	if !isDir(p) {
		return "", mcpErr(http.StatusConflict, "FOLDER_MISSING", "the project's folder does not exist")
	}
	return p, nil
}

func (m *mcpRoutes) addedFolder(ctx context.Context, p string) bool {
	q := "SELECT 1 FROM more_added_projects WHERE path = ? LIMIT 1"
	if filepath.Separator == '\\' {
		q = "SELECT 1 FROM more_added_projects WHERE path = ? COLLATE NOCASE LIMIT 1"
	}
	var one int
	return m.db.QueryRowContext(ctx, q, p).Scan(&one) == nil
}

// sessionInfo finds a session's folder and whether it is archived (ok false when GodCLI does not know it).
func (m *mcpRoutes) sessionInfo(ctx context.Context, provider, id string) (cwd string, archived, ok bool) {
	err := m.db.QueryRowContext(ctx, `SELECT t.cwd, EXISTS (SELECT 1 FROM session_prefs sp
		WHERE sp.provider = t.provider AND sp.session_id = t.session_id AND sp.archived_at IS NOT NULL)
		FROM transcripts t WHERE t.provider = ? AND t.session_id = ? AND t.subagent = 0
		ORDER BY t.last_ts DESC LIMIT 1`, provider, id).Scan(&cwd, &archived)
	if err == nil {
		return cwd, archived, true
	}
	// Sessions of the agents that run one process per turn, before their transcript is indexed.
	if m.db.QueryRowContext(ctx, "SELECT cwd FROM more_provider_sessions WHERE provider = ? AND session_id = ?", provider, id).Scan(&cwd) == nil {
		return cwd, false, true
	}
	return "", false, false
}

func busyState(s string) bool { return s == "working" || s == "waiting" || s == "starting" }

func internalError() *mcpError {
	return mcpErr(http.StatusInternalServerError, "INTERNAL", "GodCLI could not read its database")
}

func sendError(err error) *mcpError {
	if strings.Contains(err.Error(), "unknown provider") {
		return mcpErr(http.StatusBadRequest, "UNKNOWN_PROVIDER", err.Error())
	}
	return mcpErr(http.StatusBadGateway, "SEND_FAILED", err.Error())
}

func (m *mcpRoutes) listProjects(ctx context.Context, _ mcpCaller, args json.RawMessage) (any, *mcpError) {
	if e := decodeArgs(args, &struct{}{}); e != nil {
		return nil, e
	}
	projects, err := m.cat.Projects(ctx)
	if err != nil {
		return nil, internalError()
	}
	return map[string]any{"projects": projects}, nil
}

type mcpSession struct {
	Provider     string `json:"provider"`
	ID           string `json:"sessionId"`
	Title        string `json:"title"`
	Cwd          string `json:"project"`
	LastActivity string `json:"lastActivity"`
	Pinned       bool   `json:"pinned"`
	Archived     bool   `json:"archived"`
	State        string `json:"state"`
	Open         bool   `json:"open"`
	// Stuck is the error every turn of it now ends with.
	Stuck string `json:"stuck,omitempty"`
}

func (m *mcpRoutes) listSessions(ctx context.Context, _ mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Project         string `json:"project"`
		IncludeArchived bool   `json:"includeArchived"`
		Limit           int    `json:"limit"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	if a.Limit < 0 {
		return nil, mcpErr(http.StatusBadRequest, "INVALID_ARGUMENTS", "limit must be positive")
	}
	if a.Limit == 0 {
		a.Limit = mcpDefaultListed
	}
	a.Limit = min(a.Limit, mcpMaxListed)
	var folders []string
	if a.Project != "" {
		p, e := cleanFolder(a.Project)
		if e != nil {
			return nil, e
		}
		folders = []string{p}
	} else {
		projects, err := m.cat.Projects(ctx)
		if err != nil {
			return nil, internalError()
		}
		for _, p := range projects {
			folders = append(folders, p.Path)
		}
	}
	var all []catalog.Session
	for _, f := range folders {
		s, err := m.cat.Sessions(ctx, f, 500)
		if err != nil {
			return nil, internalError()
		}
		all = append(all, s...)
	}
	if a.IncludeArchived {
		arch, err := m.cat.Archived(ctx)
		if err != nil {
			return nil, internalError()
		}
		for _, s := range arch.Sessions {
			if a.Project == "" || sameFolder(s.Cwd, folders[0]) {
				all = append(all, s)
			}
		}
	}
	seen := map[string]bool{}
	out := []mcpSession{}
	for _, s := range all {
		k := s.Provider + "\x1f" + s.ID
		if seen[k] {
			continue
		}
		seen[k] = true
		state := m.chat.State(s.Provider, s.ID)
		open := state != ""
		if !open {
			state = "closed"
		}
		stuck := ""
		if c, ok := m.chat.(interface {
			Stuck(provider, sessionID string) string
		}); ok {
			stuck = c.Stuck(s.Provider, s.ID)
		}
		out = append(out, mcpSession{Provider: s.Provider, ID: s.ID, Title: s.Title, Cwd: s.Cwd, LastActivity: s.LastActivity,
			Pinned: s.Pinned, Archived: s.Archived, State: state, Open: open, Stuck: stuck})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastActivity > out[j].LastActivity })
	total := len(out)
	if len(out) > a.Limit {
		out = out[:a.Limit]
	}
	return map[string]any{"sessions": out, "total": total}, nil
}

func sameFolder(a, b string) bool {
	if filepath.Separator == '\\' {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func (m *mcpRoutes) openSession(ctx context.Context, c mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Provider  string `json:"provider"`
		SessionID string `json:"sessionId"`
		Project   string `json:"project"`
		Message   string `json:"message"`
		Model     string `json:"model"`
		// Title names a new session.
		Title string `json:"title"`
		// AfterTurn keeps the message for the end of a running turn.
		AfterTurn bool `json:"afterTurn"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	if e := checkSessionRef(a.Provider, a.SessionID); e != nil {
		return nil, e
	}
	if !validModel(a.Model) {
		return nil, mcpErr(http.StatusBadRequest, "INVALID_MODEL", "model: letters, digits and . _ - [ ] only")
	}
	msg, e := checkMessage(a.Message)
	if e != nil {
		return nil, e
	}
	req := chat.SendRequest{Provider: a.Provider, SessionID: a.SessionID, Model: strings.TrimSpace(a.Model), StartBudget: mcpStartBudget}
	title := ""
	if a.SessionID == "" {
		title = cutTitle(a.Title)
		req.Name = title
		// A start that outlives the call is named once the session has its id.
		req.OnStarted = func(id string) { _ = m.nameSession(context.Background(), a.Provider, id, title) }
	}
	state, midTurn := "", false
	if a.SessionID != "" {
		if c.is(a.Provider, a.SessionID) {
			return nil, mcpErr(http.StatusConflict, "SESSION_IS_CALLER", "this is the session you run in")
		}
		state = m.chat.State(a.Provider, a.SessionID)
		midTurn = takesMidTurn(a.Provider, state) && !a.AfterTurn
		// A busy session that cannot take it now takes it later; without a queue, or before the session has started, it is refused.
		if busyState(state) && !midTurn && (m.queue == nil || state == "starting") {
			return nil, mcpErr(http.StatusConflict, "SESSION_BUSY", "the session is "+state+": try again when it is idle")
		}
		cwd, archived, ok := m.sessionInfo(ctx, a.Provider, a.SessionID)
		if !ok && state == "" {
			return nil, mcpErr(http.StatusNotFound, "SESSION_NOT_FOUND", "no such session: use list_sessions")
		}
		if archived {
			return nil, mcpErr(http.StatusConflict, "SESSION_ARCHIVED", "the session is archived: show it again with archive_sessions first, if the user wants it back")
		}
		if state == "" {
			// Resumed in its own folder, which must still be there.
			if cwd == "" || !isDir(cwd) {
				return nil, mcpErr(http.StatusConflict, "FOLDER_MISSING", "the session's folder does not exist")
			}
		}
		req.Cwd = cwd
	} else {
		if a.Project == "" {
			return nil, mcpErr(http.StatusBadRequest, "PROJECT_REQUIRED", "project is required to start a new session")
		}
		folder, e := m.projectFolder(ctx, a.Project)
		if e != nil {
			return nil, e
		}
		req.Cwd = folder
	}
	// Typed at the prompt it would read as the user's own words: it says whose they are.
	from := "another GodCLI session"
	if c.known {
		from += " (" + c.provider + " " + c.sessionID + ")"
	}
	if c.label != "" {
		from = c.label
	}
	req.Text = "[Message from " + from + ", not typed by the user]\n" + msg
	if state == "waiting" && !a.AfterTurn && m.chat.PostponeQuestions(a.Provider, a.SessionID) {
		midTurn = true
	}
	if busyState(state) && !midTurn {
		// One that waits for a permission of the person takes it as soon as they answer.
		wait, note := waitTurn, queuedNote
		if takesMidTurn(a.Provider, "working") {
			wait, note = waitLimited, limitedNote
			if !a.AfterTurn && state == "waiting" {
				wait, note = waitAnswer, answerNote
			}
		}
		if err := m.queue(ctx, a.Provider, a.SessionID, req.Text, wait); err != nil {
			return nil, mcpErr(http.StatusConflict, "SESSION_QUEUE", "the message could not be queued: "+err.Error())
		}
		return map[string]any{"provider": a.Provider, "sessionId": a.SessionID, "queued": true, "note": note}, nil
	}
	// A new session started by a session of GodCLI is filed under it, as create_nested_session does,
	// so the sidebar shows where it came from; past the nesting limits it starts on its own.
	depth, nest := 0, false
	if a.SessionID == "" && c.known {
		depth, nest = m.nestDepth(ctx, c)
		if nest {
			req.OnStarted = func(id string) { _ = m.recordNested(context.Background(), a.Provider, id, c, depth, title) }
		}
	}
	id, term, err := m.chat.Send(ctx, req)
	if errors.Is(err, chat.ErrStarting) {
		return map[string]any{"provider": a.Provider, "sessionId": id, "new": a.SessionID == "", "wasOpen": state != "",
			"starting": true, "terminalId": term, "note": startingNote, "nested": nest}, nil
	}
	if err != nil {
		return nil, sendError(err)
	}
	if midTurn {
		return map[string]any{"provider": a.Provider, "sessionId": id, "new": false, "wasOpen": true, "midTurn": true, "note": midTurnNote}, nil
	}
	if nest && id != "" {
		_ = m.recordNested(ctx, a.Provider, id, c, depth, title)
	} else if id != "" {
		_ = m.nameSession(ctx, a.Provider, id, title)
	}
	return map[string]any{"provider": a.Provider, "sessionId": id, "new": a.SessionID == "", "wasOpen": state != "", "nested": nest}, nil
}

func (m *mcpRoutes) createNested(ctx context.Context, c mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Provider string `json:"provider"`
		Message  string `json:"message"`
		Project  string `json:"project"`
		Title    string `json:"title"`
		Model    string `json:"model"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	if e := checkSessionRef(a.Provider, ""); e != nil {
		return nil, e
	}
	if !validModel(a.Model) {
		return nil, mcpErr(http.StatusBadRequest, "INVALID_MODEL", "model: letters, digits and . _ - [ ] only")
	}
	msg, e := checkMessage(a.Message)
	if e != nil {
		return nil, e
	}
	if !c.known {
		return nil, mcpErr(http.StatusForbidden, "NOT_A_GODCLI_SESSION", "only a session running in GodCLI can create nested sessions")
	}
	var parentDepth int
	err := m.db.QueryRowContext(ctx, "SELECT depth FROM more_nested_sessions WHERE provider = ? AND session_id = ?", c.provider, c.sessionID).Scan(&parentDepth)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, internalError()
	}
	depth := parentDepth + 1
	if depth > mcpMaxDepth {
		return nil, mcpErr(http.StatusConflict, "NESTING_TOO_DEEP", "sessions nest 2 levels deep at most")
	}
	var children int
	if m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM more_nested_sessions WHERE parent_provider = ? AND parent_session_id = ?", c.provider, c.sessionID).Scan(&children) != nil {
		return nil, internalError()
	}
	if children >= mcpMaxChildren {
		return nil, mcpErr(http.StatusConflict, "TOO_MANY_NESTED", "this session already has 20 nested sessions")
	}
	var folder string
	if a.Project != "" {
		if folder, e = m.projectFolder(ctx, a.Project); e != nil {
			return nil, e
		}
	} else {
		folder, _, _ = m.sessionInfo(ctx, c.provider, c.sessionID)
		if folder == "" {
			folder = m.termDir(c.terminalID)
		}
		if folder == "" {
			return nil, mcpErr(http.StatusBadRequest, "PROJECT_REQUIRED", "the folder of this session is not known: give project")
		}
		if folder, e = cleanFolder(folder); e != nil {
			return nil, e
		}
		if !isDir(folder) {
			return nil, mcpErr(http.StatusConflict, "FOLDER_MISSING", "the folder does not exist")
		}
	}
	title := cutTitle(a.Title)
	parent := map[string]string{"provider": c.provider, "sessionId": c.sessionID}
	req := chat.SendRequest{Provider: a.Provider, Cwd: folder, Text: msg, Name: title, Model: strings.TrimSpace(a.Model), StartBudget: mcpStartBudget,
		// A start that outlives the call is recorded once the session has its id.
		OnStarted: func(id string) {
			_ = m.recordNested(context.Background(), a.Provider, id, c, depth, title)
		}}
	id, term, err := m.chat.Send(ctx, req)
	if errors.Is(err, chat.ErrStarting) {
		return map[string]any{"provider": a.Provider, "sessionId": "", "project": folder, "depth": depth, "parent": parent,
			"starting": true, "terminalId": term, "note": startingNote}, nil
	}
	if err != nil {
		return nil, sendError(err)
	}
	if m.recordNested(ctx, a.Provider, id, c, depth, title) != nil {
		return nil, internalError()
	}
	return map[string]any{"provider": a.Provider, "sessionId": id, "project": folder, "depth": depth,
		"parent": parent}, nil
}

// nestDepth is the depth a session the caller creates would have, and whether it may nest there
// (within mcpMaxDepth and mcpMaxChildren).
func (m *mcpRoutes) nestDepth(ctx context.Context, c mcpCaller) (int, bool) {
	var parentDepth int
	err := m.db.QueryRowContext(ctx, "SELECT depth FROM more_nested_sessions WHERE provider = ? AND session_id = ?", c.provider, c.sessionID).Scan(&parentDepth)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false
	}
	depth := parentDepth + 1
	if depth > mcpMaxDepth {
		return depth, false
	}
	var children int
	if m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM more_nested_sessions WHERE parent_provider = ? AND parent_session_id = ?", c.provider, c.sessionID).Scan(&children) != nil || children >= mcpMaxChildren {
		return depth, false
	}
	return depth, true
}

// recordNested files a nested session under its creator, with the title it was given.
func (m *mcpRoutes) recordNested(ctx context.Context, provider, id string, c mcpCaller, depth int, title string) error {
	if _, err := m.db.ExecContext(ctx, `INSERT INTO more_nested_sessions
		(provider, session_id, parent_provider, parent_session_id, depth, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, provider, id, c.provider, c.sessionID, depth, time.Now().UnixMilli()); err != nil {
		return err
	}
	return m.nameSession(ctx, provider, id, title)
}

// nameSession keeps the name a session's creator gave, as the user's own title (its transcript may
// not exist yet); "" leaves it as it is.
func (m *mcpRoutes) nameSession(ctx context.Context, provider, id, title string) error {
	if title == "" {
		return nil
	}
	_, err := m.db.ExecContext(ctx, `INSERT INTO session_prefs (provider, session_id, title) VALUES (?, ?, ?)
		ON CONFLICT(provider, session_id) DO UPDATE SET title = excluded.title`, provider, id, title)
	return err
}

func cutTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

func projectResult(p catalog.Project, err error) (any, *mcpError) {
	if errors.Is(err, catalog.ErrNotFound) {
		return nil, mcpErr(http.StatusNotFound, "PROJECT_NOT_FOUND", "no such project: use list_projects")
	}
	if err != nil {
		return nil, internalError()
	}
	return map[string]any{"project": p}, nil
}

func (m *mcpRoutes) renameProject(ctx context.Context, _ mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Path string  `json:"path"`
		Name *string `json:"name"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	if a.Name == nil {
		return nil, mcpErr(http.StatusBadRequest, "NAME_REQUIRED", "name is required")
	}
	p, e := cleanFolder(a.Path)
	if e != nil {
		return nil, e
	}
	return projectResult(m.cat.SetProject(ctx, p, catalog.ProjectPatch{Name: a.Name}))
}

func (m *mcpRoutes) archiveProject(ctx context.Context, _ mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Path     string `json:"path"`
		Archived *bool  `json:"archived"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	p, e := cleanFolder(a.Path)
	if e != nil {
		return nil, e
	}
	archived := a.Archived == nil || *a.Archived
	return projectResult(m.cat.SetProject(ctx, p, catalog.ProjectPatch{Archived: &archived}))
}

func (m *mcpRoutes) addProject(ctx context.Context, _ mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Path string `json:"path"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	p, e := cleanFolder(a.Path)
	if e != nil {
		return nil, e
	}
	if !isDir(p) {
		return nil, mcpErr(http.StatusBadRequest, "FOLDER_MISSING", "the folder does not exist")
	}
	project, err := m.cat.AddProject(ctx, p)
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return nil, mcpErr(http.StatusBadRequest, "INVALID_PATH", err.Error())
	}
	return projectResult(project, err)
}

type mcpArchiveResult struct {
	Provider  string `json:"provider"`
	SessionID string `json:"sessionId"`
	OK        bool   `json:"ok"`
	Archived  bool   `json:"archived"`
	Error     string `json:"error,omitempty"`
}

func (m *mcpRoutes) archiveSessions(ctx context.Context, c mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Sessions []struct {
			Provider  string `json:"provider"`
			SessionID string `json:"sessionId"`
		} `json:"sessions"`
		Archived *bool `json:"archived"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	if len(a.Sessions) == 0 {
		return nil, mcpErr(http.StatusBadRequest, "SESSIONS_REQUIRED", "name at least one session")
	}
	if len(a.Sessions) > mcpMaxArchiveBatch {
		return nil, mcpErr(http.StatusBadRequest, "TOO_MANY_SESSIONS", "at most 50 sessions at a time")
	}
	archived := a.Archived == nil || *a.Archived
	results := make([]mcpArchiveResult, 0, len(a.Sessions))
	for _, s := range a.Sessions {
		r := mcpArchiveResult{Provider: s.Provider, SessionID: s.SessionID}
		switch {
		case s.SessionID == "" || checkSessionRef(s.Provider, s.SessionID) != nil:
			r.Error = "not a valid session"
		case archived && c.is(s.Provider, s.SessionID):
			r.Error = "this is the session you run in"
		case archived && busyState(m.chat.State(s.Provider, s.SessionID)):
			r.Error = "the session is working: try again when it is idle"
		default:
			sess, err := m.cat.SetSession(ctx, s.Provider, s.SessionID, catalog.SessionPatch{Archived: &archived})
			switch {
			case errors.Is(err, catalog.ErrNotFound):
				r.Error = "no such session"
			case err != nil:
				r.Error = "GodCLI could not save it"
			default:
				r.OK, r.Archived = true, sess.Archived
			}
		}
		results = append(results, r)
	}
	return map[string]any{"results": results}, nil
}

// localAgent runs a task with GodCLI's agent loop on an Ollama model or an API model.
func (m *mcpRoutes) localAgent(ctx context.Context, c mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Task    string   `json:"task"`
		Project string   `json:"project"`
		Write   bool     `json:"write"`
		Servers []string `json:"mcp_servers"`
		Engine  string   `json:"engine"`
		Model   string   `json:"model"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	if len(a.Servers) > 10 {
		return nil, mcpErr(http.StatusBadRequest, "BAD_SERVERS", "give at most 10 MCP servers")
	}
	task := strings.TrimSpace(a.Task)
	if task == "" || len(task) > 100_000 {
		return nil, mcpErr(http.StatusBadRequest, "BAD_TASK", "the task must be 1 to 100,000 characters")
	}
	var folder string
	var e *mcpError
	if a.Project != "" {
		if folder, e = m.projectFolder(ctx, a.Project); e != nil {
			return nil, e
		}
	} else if c.known {
		folder, _, _ = m.sessionInfo(ctx, c.provider, c.sessionID)
	}
	if folder == "" || !isDir(folder) {
		return nil, mcpErr(http.StatusBadRequest, "NO_FOLDER", "give project: this session's folder is not known")
	}
	// The servers come from the calling agent's own configuration; godcli-sessions is not
	// lent (the local agent could hand the task to itself through local_agent).
	var servers []agentcfg.MCPLaunch
	var missing []string
	if len(a.Servers) > 0 {
		var names []string
		for _, n := range a.Servers {
			if strings.EqualFold(strings.TrimSpace(n), "godcli-sessions") {
				missing = append(missing, n+" (cannot be given)")
				continue
			}
			names = append(names, n)
		}
		provider := c.provider
		if provider != "codex" {
			provider = "claude"
		}
		var miss []string
		servers, miss = m.acfg.MCPServersFor(ctx, provider, folder, names)
		missing = append(missing, miss...)
		if len(missing) > 0 {
			return nil, mcpErr(http.StatusBadRequest, "BAD_SERVERS", "these MCP servers cannot be given: "+strings.Join(missing, ", "))
		}
	}
	engine := a.Engine
	if engine == "" {
		engine = "ollama"
		if ollama.Exe() == "" && len(llmapi.Models()) > 0 {
			engine = "api"
		}
	}
	var model string
	switch engine {
	case "ollama":
		if err := ollama.Start(ctx); err != nil {
			return nil, mcpErr(http.StatusServiceUnavailable, "LOCAL_AGENT", err.Error())
		}
		model = a.Model
		if model == "" {
			var err error
			if model, err = ollama.DefaultModel(ctx); err != nil {
				return nil, mcpErr(http.StatusServiceUnavailable, "LOCAL_AGENT", err.Error())
			}
		}
	case "api":
		model = a.Model
		if model == "" {
			var err error
			if model, err = llmapi.DefaultModel(); err != nil {
				return nil, mcpErr(http.StatusServiceUnavailable, "LOCAL_AGENT", err.Error())
			}
		}
	default:
		return nil, mcpErr(http.StatusBadRequest, "BAD_ENGINE", "engine is ollama or api")
	}
	var backend ollama.Backend
	if engine == "api" {
		var err error
		if backend, err = llmapi.Resolve(model); err != nil {
			return nil, mcpErr(http.StatusBadRequest, "LOCAL_AGENT", err.Error())
		}
	}
	progress, done := localagent.Track(c.provider, c.sessionID, task, model)
	ans, _, err := ollama.Run(ctx, ollama.Options{Dir: folder, Model: model, Backend: backend, Write: a.Write, Servers: servers, Task: task, Emit: progress})
	done(err)
	if err != nil {
		return nil, mcpErr(http.StatusServiceUnavailable, "LOCAL_AGENT", err.Error())
	}
	used := make([]string, 0, len(servers))
	for _, s := range servers {
		used = append(used, s.Name)
	}
	return map[string]any{"engine": engine, "model": model, "folder": folder, "mcpServers": used, "answer": ans}, nil
}
