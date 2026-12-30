package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

const (
	mcpSID1 = "11111111-1111-1111-1111-111111111111"
	mcpSID2 = "22222222-2222-2222-2222-222222222222"
	mcpTok  = "test-hook-token"
)

type mcpFixture struct {
	cat     *catalog.Catalog
	project string
	m       *mcpRoutes
	d       Deps
}

// newMCPFixture indexes two Claude sessions run in a temporary project folder.
func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	root := t.TempDir()
	project := filepath.Join(root, "shop")
	os.MkdirAll(project, 0o755)
	roots := catalog.Roots{ClaudeProjects: filepath.Join(root, "projects"), CodexSessions: filepath.Join(root, "codex", "sessions")}
	cwd, _ := json.Marshal(project)
	for i, sid := range []string{mcpSID1, mcpSID2} {
		path := filepath.Join(roots.ClaudeProjects, "shop", sid+".jsonl")
		os.MkdirAll(filepath.Dir(path), 0o755)
		line := strings.NewReplacer("SID", sid, "CWD", string(cwd), "N", string(rune('0'+i))).Replace(
			`{"type":"user","uuid":"u","parentUuid":null,"sessionId":"SID","cwd":CWD,"timestamp":"2026-12-19T09:0N:00.000Z","message":{"role":"user","content":"task N"}}` + "\n")
		os.WriteFile(path, []byte(line), 0o644)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cat := catalog.New(db, roots)
	if _, err := cat.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	f := &mcpFixture{cat: cat, project: project}
	f.d = Deps{Catalog: cat, DB: db}
	f.m = &mcpRoutes{cat: cat, db: db, termDir: func(string) string { return "" }}
	return f
}

type fakeMCPChat struct {
	mu      sync.Mutex
	states  map[string]string    // provider/id → state
	terms   map[string][2]string // terminal → provider, id
	sends   []chat.SendRequest
	nextID  string
	sendErr error
	// startErr is returned after the send is recorded (as chat.ErrStarting is).
	startErr error
	// asking: the waiting sessions ask a question, not a permission.
	asking bool
}

func (f *fakeMCPChat) PostponeQuestions(_, _ string) bool { return f.asking }

func (f *fakeMCPChat) HookToken() string { return mcpTok }
func (f *fakeMCPChat) State(p, id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.states[p+"/"+id]
}
func (f *fakeMCPChat) SessionOfTerminal(t string) (string, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.terms[t]
	return s[0], s[1], ok
}
func (f *fakeMCPChat) Send(_ context.Context, r chat.SendRequest) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr != nil {
		return "", "", f.sendErr
	}
	f.sends = append(f.sends, r)
	if f.startErr != nil {
		return r.SessionID, "t", f.startErr
	}
	if r.SessionID != "" {
		return r.SessionID, "t", nil
	}
	return f.nextID, "t", nil
}

type mcpCall struct {
	remote string
	token  *string
	tunnel bool
	raw    string
}

func mcpDo(h http.Handler, tool, terminal, args string, opts ...func(*mcpCall)) *httptest.ResponseRecorder {
	tok := mcpTok
	c := mcpCall{remote: "127.0.0.1:5000", token: &tok}
	for _, o := range opts {
		o(&c)
	}
	body := c.raw
	if body == "" {
		if args == "" {
			args = "{}"
		}
		tj, _ := json.Marshal(terminal)
		body = `{"terminalId":` + string(tj) + `,"arguments":` + args + "}"
	}
	req := httptest.NewRequest("POST", "/api/hooks/mcp/"+tool, strings.NewReader(body))
	req.RemoteAddr = c.remote
	if c.token != nil {
		req.Header.Set(hookcli.TokenHeader, *c.token)
	}
	if c.tunnel {
		req = req.WithContext(context.WithValue(req.Context(), tunnelKey{}, true))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, status int, contains ...string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	for _, s := range contains {
		if !strings.Contains(rec.Body.String(), s) {
			t.Fatalf("%q missing in %s", s, rec.Body)
		}
	}
}

// The real chat service: who may call, and what is checked before any agent starts.
func TestSessionsMCPAccess(t *testing.T) {
	f := newMCPFixture(t)
	svc := chat.New(chat.Config{Catalog: f.cat, Terminals: terminals.NewManager(), DB: f.d.DB, HookToken: mcpTok, HookURL: "http://127.0.0.1:1"})
	f.d.Chat, f.d.Terminals = svc, terminals.NewManager()
	mux := http.NewServeMux()
	// Next to the hook route of the chat block, without a pattern conflict.
	(&chatRoutes{svc: svc}).register(mux)
	registerSessionsMCP(mux, nil, f.d)

	expect(t, mcpDo(mux, "list_projects", "", ""), 200, `"projects"`, `"sessionCount":2`)
	wrong, empty := "nope", ""
	expect(t, mcpDo(mux, "list_projects", "", "", func(c *mcpCall) { c.token = &wrong }), 403, "FORBIDDEN")
	expect(t, mcpDo(mux, "list_projects", "", "", func(c *mcpCall) { c.token = &empty }), 403)
	expect(t, mcpDo(mux, "list_projects", "", "", func(c *mcpCall) { c.token = nil }), 403)
	expect(t, mcpDo(mux, "list_projects", "", "", func(c *mcpCall) { c.remote = "192.168.1.20:5000" }), 403)
	expect(t, mcpDo(mux, "list_projects", "", "", func(c *mcpCall) { c.tunnel = true }), 403)
	expect(t, mcpDo(mux, "delete_sessions", "", ""), 404, "UNKNOWN_TOOL")
	expect(t, mcpDo(mux, "list_projects", "", "", func(c *mcpCall) { c.raw = `{"terminalId":"","arguments":{},"extra":1}` }), 400)
	expect(t, mcpDo(mux, "list_projects", "", `{"all":true}`), 400, "INVALID_ARGUMENTS")
	big := `{"terminalId":"","arguments":{"message":"` + strings.Repeat("a", mcpBodyLimit) + `"}}`
	expect(t, mcpDo(mux, "open_session", "", "", func(c *mcpCall) { c.raw = big }), 400)
	// Refused before Send: no CLI starts.
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"claude","sessionId":"`+mcpSID1+`","message":"  "}`), 400, "MESSAGE_REQUIRED")
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"Claude Code","message":"hi"}`), 400, "INVALID_PROVIDER")
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"claude","sessionId":"../x","message":"hi"}`), 400, "INVALID_SESSION_ID")
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"claude","message":"hi"}`), 400, "PROJECT_REQUIRED")
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"claude","project":"\\\\server\\share","message":"hi"}`), 400, "INVALID_PATH")
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"claude","sessionId":"33333333-3333-3333-3333-333333333333","message":"hi"}`), 404, "SESSION_NOT_FOUND")
	expect(t, mcpDo(mux, "create_nested_session", "unknown-terminal", `{"provider":"claude","message":"hi"}`), 403, "NOT_A_GODCLI_SESSION")
	expect(t, mcpDo(mux, "list_sessions", "", ""), 200, `"state":"closed"`, `"open":false`, `"total":2`)
}

func TestSessionsMCPTools(t *testing.T) {
	f := newMCPFixture(t)
	fc := &fakeMCPChat{states: map[string]string{}, terms: map[string][2]string{"term-a": {"claude", mcpSID1}}, nextID: "child-1"}
	f.m.chat = fc
	mux := http.NewServeMux()
	f.m.register(mux)
	db := f.d.DB
	projArg, _ := json.Marshal(f.project)
	proj := string(projArg)

	// list_sessions: states, limit, project filter.
	fc.states["claude/"+mcpSID2] = "working"
	rec := mcpDo(mux, "list_sessions", "", `{"limit":1}`)
	expect(t, rec, 200, `"total":2`, mcpSID2, `"state":"working"`, `"open":true`)
	if strings.Contains(rec.Body.String(), mcpSID1) {
		t.Fatalf("limit ignored: %s", rec.Body)
	}
	expect(t, mcpDo(mux, "list_sessions", "", `{"project":`+proj+`,"limit":500}`), 200, mcpSID1, mcpSID2)
	expect(t, mcpDo(mux, "list_sessions", "", `{"limit":-1}`), 400)

	// open_session refusals.
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID1+`","message":"hi"}`), 409, "SESSION_IS_CALLER")
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"hi","afterTurn":true}`), 409, "SESSION_BUSY")
	for _, s := range []string{"waiting", "starting"} {
		fc.states["claude/"+mcpSID2] = s
		expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"hi"}`), 409, "SESSION_BUSY")
	}
	// With a queue a busy session takes the message for the end of its turn.
	var queued []string
	var after []queueWait
	f.m.queue = func(_ context.Context, provider, id, text string, wait queueWait) error {
		after = append(after, wait)
		queued = append(queued, provider+"/"+id+" "+text)
		return nil
	}
	fc.states["claude/"+mcpSID2] = "working"
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"hi","afterTurn":true}`), 200, `"queued":true`)
	fc.states["claude/"+mcpSID2] = "waiting"
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"hi"}`), 200, `"queued":true`)
	fc.states["claude/"+mcpSID2] = "starting"
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"hi"}`), 409, "SESSION_BUSY")
	if len(queued) != 2 || !strings.HasPrefix(queued[0], "claude/"+mcpSID2+" [Message from another GodCLI session") {
		t.Fatalf("queued: %q", queued)
	}
	if after[0] != waitLimited || after[1] != waitAnswer {
		t.Fatalf("waits: %v", after)
	}
	// One that asks the person a question goes on, and reads it now.
	fc.states["claude/"+mcpSID2], fc.asking = "waiting", true
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"now"}`), 200, `"midTurn":true`)
	if len(queued) != 2 || len(fc.sends) != 1 {
		t.Fatalf("queued %q, sent %+v", queued, fc.sends)
	}
	fc.asking, fc.sends = false, nil
	f.m.queue = nil

	unknown, _ := json.Marshal(filepath.Join(t.TempDir()))
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","project":`+string(unknown)+`,"message":"hi"}`), 404, "PROJECT_NOT_FOUND")
	if len(fc.sends) != 0 {
		t.Fatalf("sent despite a refusal: %+v", fc.sends)
	}

	// open_session: a session that works reads the message in its running turn.
	fc.states["claude/"+mcpSID2] = "working"
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"now"}`), 200, `"midTurn":true`)
	if len(fc.sends) != 1 || !strings.HasSuffix(fc.sends[0].Text, "\nnow") {
		t.Fatalf("mid turn: %+v", fc.sends)
	}
	fc.sends = nil
	for provider, want := range map[string]bool{"claude": true, "codex": true, "cursor": false, "opencode": false} {
		if takesMidTurn(provider, "working") != want || takesMidTurn(provider, "waiting") {
			t.Errorf("takesMidTurn %s", provider)
		}
	}

	// open_session: an idle session, then a new one.
	fc.states["claude/"+mcpSID2] = "idle"
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"hi there"}`), 200, `"wasOpen":true`, `"new":false`)
	s := fc.sends[0]
	if s.SessionID != mcpSID2 || s.Cwd != f.project || !strings.HasSuffix(s.Text, "\nhi there") || !strings.Contains(s.Text, "not typed by the user") {
		t.Fatalf("send: %+v", s)
	}
	fc.nextID = "new-1"
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"codex","project":`+proj+`,"message":"go","title":" Suoni  e voce "}`), 200, `"sessionId":"new-1"`, `"new":true`)
	if got := f.m.titleOf(context.Background(), "codex", "new-1"); got != "Suoni e voce" || fc.sends[1].Name != got {
		t.Fatalf("title %q, sent %+v", got, fc.sends[1])
	}
	if s := fc.sends[1]; s.SessionID != "" || s.Provider != "codex" || s.Cwd != f.project {
		t.Fatalf("new session: %+v", s)
	}
	fc.sendErr = errors.New(`unknown provider "zed"`)
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"zed","project":`+proj+`,"message":"go"}`), 400, "UNKNOWN_PROVIDER")
	fc.sendErr = nil

	// open_session: the model reaches the start, a bad one is refused, and an
	// agent still starting past the budget answers "starting".
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"codex","project":`+proj+`,"message":"go","model":"gpt-6.3-astra"}`), 200)
	if s := fc.sends[len(fc.sends)-1]; s.Model != "gpt-6.3-astra" || s.StartBudget != mcpStartBudget {
		t.Fatalf("model send: %+v", s)
	}
	n0 := len(fc.sends)
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"codex","project":`+proj+`,"message":"go","model":"x; rm"}`), 400, "INVALID_MODEL")
	if len(fc.sends) != n0 {
		t.Fatal("sent with an invalid model")
	}
	fc.startErr = chat.ErrStarting
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"codex","project":`+proj+`,"message":"go"}`), 200, `"starting":true`, `"terminalId":"t"`)
	fc.nextID = "late-1"
	expect(t, mcpDo(mux, "create_nested_session", "term-a", `{"provider":"codex","message":"slow","title":"Lenta","model":"gpt-6.3-astra"}`), 200, `"starting":true`, `"depth":1`)
	fc.startErr = nil
	late := fc.sends[len(fc.sends)-1]
	if late.OnStarted == nil || late.Model != "gpt-6.3-astra" {
		t.Fatalf("nested start: %+v", late)
	}
	late.OnStarted("late-1") // the start ends after the call
	var lateTitle string
	if err := db.QueryRow("SELECT s.title FROM session_prefs s JOIN more_nested_sessions n ON n.session_id = s.session_id WHERE s.session_id = 'late-1' AND n.parent_session_id = ?", mcpSID1).Scan(&lateTitle); err != nil || lateTitle != "Lenta" {
		t.Fatalf("late nested row: %q %v", lateTitle, err)
	}

	// open_session: a new session started by a GodCLI session is filed under it.
	fc.nextID = "opened-1"
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","project":`+proj+`,"message":"go"}`), 200, `"sessionId":"opened-1"`, `"nested":true`)
	var openedParent string
	if err := db.QueryRow("SELECT parent_session_id FROM more_nested_sessions WHERE session_id = 'opened-1'").Scan(&openedParent); err != nil || openedParent != mcpSID1 {
		t.Fatalf("opened session not nested: %q %v", openedParent, err)
	}
	// Without a known caller it stays on its own.
	fc.nextID = "opened-2"
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"claude","project":`+proj+`,"message":"go"}`), 200, `"nested":false`)
	_ = db.QueryRow("DELETE FROM more_nested_sessions WHERE session_id = 'opened-1'").Scan()

	// create_nested_session: depth 1 under a top-level caller, in the caller's folder.
	fc.nextID = "child-1"
	expect(t, mcpDo(mux, "create_nested_session", "term-a", `{"provider":"claude","message":"sub task","title":" Prove "}`), 200, `"depth":1`, `"sessionId":"child-1"`)
	var title string
	if err := db.QueryRow("SELECT title FROM session_prefs WHERE provider = 'claude' AND session_id = 'child-1'").Scan(&title); err != nil || title != "Prove" {
		t.Fatalf("title: %q %v", title, err)
	}
	if s := fc.sends[len(fc.sends)-1]; s.Cwd != f.project || s.SessionID != "" || s.Text != "sub task" || s.Name != "Prove" {
		t.Fatalf("nested send: %+v", s)
	}
	var depth int
	var parent string
	if err := db.QueryRow("SELECT depth, parent_session_id FROM more_nested_sessions WHERE session_id = 'child-1'").Scan(&depth, &parent); err != nil || depth != 1 || parent != mcpSID1 {
		t.Fatalf("row: %d %s %v", depth, parent, err)
	}
	// The child nests one more (depth 2), the grandchild no more.
	fc.terms["term-b"] = [2]string{"claude", "child-1"}
	fc.nextID = "grandchild-1"
	expect(t, mcpDo(mux, "create_nested_session", "term-b", `{"provider":"claude","message":"deeper","project":`+proj+`}`), 200, `"depth":2`)
	fc.terms["term-c"] = [2]string{"claude", "grandchild-1"}
	n := len(fc.sends)
	expect(t, mcpDo(mux, "create_nested_session", "term-c", `{"provider":"claude","message":"too deep","project":`+proj+`}`), 409, "NESTING_TOO_DEEP")
	// A row written directly counts the same.
	db.Exec("INSERT INTO more_nested_sessions VALUES ('codex', 'deep', 'claude', 'x', 2, 0)")
	fc.terms["term-d"] = [2]string{"codex", "deep"}
	expect(t, mcpDo(mux, "create_nested_session", "term-d", `{"provider":"claude","message":"too deep","project":`+proj+`}`), 409, "NESTING_TOO_DEEP")
	expect(t, mcpDo(mux, "create_nested_session", "", `{"provider":"claude","message":"x"}`), 403, "NOT_A_GODCLI_SESSION")
	if len(fc.sends) != n {
		t.Fatal("a refused nested session was started")
	}

	// archive_sessions: per item.
	fc.states["claude/"+mcpSID2] = "working"
	rec = mcpDo(mux, "archive_sessions", "term-a", `{"sessions":[{"provider":"claude","sessionId":"`+mcpSID1+`"},{"provider":"claude","sessionId":"`+mcpSID2+`"},{"provider":"claude","sessionId":"nope"},{"provider":"claude","sessionId":"../x"}]}`)
	expect(t, rec, 200, "the session you run in", "working", "no such session", "not a valid session")
	if strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("archived a refused session: %s", rec.Body)
	}
	fc.states["claude/"+mcpSID2] = ""
	expect(t, mcpDo(mux, "archive_sessions", "term-a", `{"sessions":[{"provider":"claude","sessionId":"`+mcpSID2+`"}]}`), 200, `"ok":true`, `"archived":true`)
	expect(t, mcpDo(mux, "list_sessions", "", `{"includeArchived":true}`), 200, mcpSID2, `"archived":true`)
	expect(t, mcpDo(mux, "open_session", "term-a", `{"provider":"claude","sessionId":"`+mcpSID2+`","message":"hi"}`), 409, "SESSION_ARCHIVED")
	// Showing it again is allowed for the caller's own session too.
	expect(t, mcpDo(mux, "archive_sessions", "term-a", `{"archived":false,"sessions":[{"provider":"claude","sessionId":"`+mcpSID1+`"},{"provider":"claude","sessionId":"`+mcpSID2+`"}]}`), 200, `"archived":false`)
	many := strings.TrimSuffix(strings.Repeat(`{"provider":"claude","sessionId":"a"},`, 51), ",")
	expect(t, mcpDo(mux, "archive_sessions", "", `{"sessions":[`+many+`]}`), 400, "TOO_MANY_SESSIONS")
	expect(t, mcpDo(mux, "archive_sessions", "", `{"sessions":[]}`), 400, "SESSIONS_REQUIRED")

	// Projects.
	expect(t, mcpDo(mux, "rename_project", "", `{"path":`+proj+`,"name":"Shop"}`), 200, `"name":"Shop"`)
	expect(t, mcpDo(mux, "rename_project", "", `{"path":`+string(unknown)+`,"name":"x"}`), 404, "PROJECT_NOT_FOUND")
	expect(t, mcpDo(mux, "rename_project", "", `{"path":"relative\\dir","name":"x"}`), 400, "INVALID_PATH")
	expect(t, mcpDo(mux, "archive_project", "", `{"path":`+proj+`}`), 200, `"archived":true`)
	expect(t, mcpDo(mux, "archive_project", "", `{"path":`+proj+`,"archived":false}`), 200, `"archived":false`)
	added := filepath.Join(t.TempDir(), "new")
	os.MkdirAll(added, 0o755)
	addedArg, _ := json.Marshal(added)
	expect(t, mcpDo(mux, "add_project", "", `{"path":`+string(addedArg)+`}`), 200, `"sessionCount":0`)
	expect(t, mcpDo(mux, "add_project", "", `{"path":`+string(addedArg)[:len(addedArg)-1]+`\\..\\new"}`), 400, "INVALID_PATH")
	missing, _ := json.Marshal(filepath.Join(added, "missing"))
	expect(t, mcpDo(mux, "add_project", "", `{"path":`+string(missing)+`}`), 400, "FOLDER_MISSING")
	// A folder added by hand takes new sessions.
	expect(t, mcpDo(mux, "open_session", "", `{"provider":"claude","project":`+string(addedArg)+`,"message":"go"}`), 200)
}
