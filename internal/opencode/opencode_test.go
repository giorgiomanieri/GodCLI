package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_OPENCODE"); mode != "" {
		fakeServe(mode)
		return
	}
	os.Exit(m.Run())
}

// fakeServe is a tiny "opencode serve": enough of the API for one turn.
func fakeServe(mode string) {
	port := ""
	for _, a := range os.Args {
		if v, ok := strings.CutPrefix(a, "--port="); ok {
			port = v
		}
	}
	if mode == "crash" {
		fmt.Fprintln(os.Stderr, "Error: no provider configured")
		os.Exit(1)
	}
	out := os.Getenv("FAKE_OPENCODE_OUT")
	logf := func(s string) {
		f, _ := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, s)
		f.Close()
	}
	events := make(chan string, 64)
	emit := func(typ string, props any) {
		b, _ := json.Marshal(map[string]any{"type": typ, "properties": props})
		events <- string(b)
	}
	sid := "ses_new1"
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if _, pw, ok := r.BasicAuth(); !ok || pw != os.Getenv("OPENCODE_SERVER_PASSWORD") {
			w.WriteHeader(401)
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"server.connected\",\"properties\":{}}\n\n")
			w.(http.Flusher).Flush()
			for {
				select {
				case e := <-events:
					fmt.Fprint(w, "data: "+e+"\n\n")
					w.(http.Flusher).Flush()
				case <-r.Context().Done():
					return
				}
			}
		case r.URL.Path == "/session":
			w.Write([]byte(`{"id":"` + sid + `"}`))
		case strings.HasSuffix(r.URL.Path, "/prompt_async"):
			sid = strings.Split(r.URL.Path, "/")[2]
			logf("prompt " + string(body) + " dir=" + r.Header.Get("x-opencode-directory"))
			w.WriteHeader(204)
			go func() {
				emit("session.status", map[string]any{"sessionID": sid, "status": map[string]string{"type": "busy"}})
				emit("message.updated", map[string]any{"info": map[string]string{"id": "msg_u", "role": "user", "sessionID": sid}})
				emit("message.part.updated", map[string]any{"part": map[string]any{"sessionID": sid, "messageID": "msg_u", "type": "text", "text": "the question"}})
				emit("message.part.updated", map[string]any{"part": map[string]any{"sessionID": "other", "messageID": "m", "type": "text", "text": "not ours"}})
				emit("message.part.updated", map[string]any{"part": map[string]any{"sessionID": sid, "messageID": "msg_a", "type": "tool", "tool": "bash", "state": map[string]string{"status": "running"}}})
				emit("message.part.updated", map[string]any{"part": map[string]any{"sessionID": sid, "messageID": "msg_a", "type": "text", "text": "hello from opencode"}})
				if mode == "ok" {
					emit("permission.asked", map[string]any{"id": "per_1", "sessionID": sid, "permission": "bash", "patterns": []string{"ls"}, "always": []string{"ls *"}})
				}
			}()
		case strings.HasPrefix(r.URL.Path, "/permission/"):
			logf("reply " + strings.Split(r.URL.Path, "/")[2] + " " + string(body))
			w.Write([]byte("true"))
			go func() {
				emit("permission.replied", map[string]any{"requestID": "per_1"})
				emit("session.status", map[string]any{"sessionID": sid, "status": map[string]string{"type": "idle"}})
			}()
		case strings.HasSuffix(r.URL.Path, "/abort"):
			logf("abort")
			w.Write([]byte("true"))
		default:
			w.WriteHeader(404)
		}
	})
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		os.Exit(2)
	}
	fmt.Println("opencode server listening on http://127.0.0.1:" + port)
	http.Serve(l, mux)
}

func newProvider(t *testing.T) (*Provider, *catalog.Catalog, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cat := catalog.New(db, catalog.Roots{})
	cat.SetMirrors(filepath.Join(dir, "mirrors"))
	return New(filepath.Join(dir, "oc", "opencode.db"), db, cat), cat, dir
}

func fake(t *testing.T, p *Provider, mode string) string {
	exe, _ := os.Executable()
	p.SetLookPath(func(name string) (string, error) {
		if name != Binary {
			return "", os.ErrNotExist
		}
		return exe, nil
	})
	out := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_OPENCODE", mode)
	t.Setenv("FAKE_OPENCODE_OUT", out)
	return out
}

type rec struct {
	mu      sync.Mutex
	started []string
	tools   []string
	texts   []string
	asked   []chat.PermissionRequest
	startC  chan string
	answer  *chat.Decision
}

func (r *rec) events() chat.TurnEvents {
	r.startC = make(chan string, 2)
	return chat.TurnEvents{
		Started:  func(id string) { r.mu.Lock(); r.started = append(r.started, id); r.mu.Unlock(); r.startC <- id },
		Activity: func(tool string) { r.mu.Lock(); r.tools = append(r.tools, tool); r.mu.Unlock() },
		Text:     func(s string) { r.mu.Lock(); r.texts = append(r.texts, s); r.mu.Unlock() },
		Permission: func(_ context.Context, req chat.PermissionRequest) *chat.Decision {
			r.mu.Lock()
			r.asked = append(r.asked, req)
			r.mu.Unlock()
			return r.answer
		},
	}
}

func TestRunTurnWithPermission(t *testing.T) {
	p, _, dir := newProvider(t)
	logPath := fake(t, p, "ok")
	r := &rec{answer: &chat.Decision{Behavior: "allow", UpdatedPermissions: json.RawMessage(`[{"x":1}]`)}}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err := p.RunTurn(ctx, chat.Turn{Cwd: dir, Text: "ciao", Model: "anthropic/claude-opus-5-5", Effort: "high"}, r.events())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.started) != 1 || r.started[0] != "ses_new1" {
		t.Fatalf("started %v", r.started)
	}
	if len(r.texts) != 1 || r.texts[0] != "hello from opencode" {
		t.Fatalf("only the answer's text of this session: %v", r.texts)
	}
	if len(r.asked) != 1 || r.asked[0].ToolName != "bash" || !strings.Contains(string(r.asked[0].Input), `"ls"`) {
		t.Fatalf("asked %+v", r.asked)
	}
	logged, _ := os.ReadFile(logPath)
	s := string(logged)
	for _, want := range []string{`"providerID":"anthropic"`, `"modelID":"claude-opus-5-5"`, `"variant":"high"`, `"text":"ciao"`, `reply per_1 {"message":"","reply":"always"}`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in\n%s", want, s)
		}
	}
	if !strings.Contains(s, "dir="+encodeURIComponent(dir)) {
		t.Fatalf("directory header: %s", s)
	}
}

func TestRunTurnStopAborts(t *testing.T) {
	p, _, dir := newProvider(t)
	logPath := fake(t, p, "sleep")
	r := &rec{}
	ev := r.events()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.RunTurn(ctx, chat.Turn{SessionID: "ses_old", Cwd: dir, Text: "x"}, ev) }()
	select {
	case id := <-r.startC:
		if id != "ses_old" {
			t.Fatalf("resumed id %s", id)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("never started")
	}
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stop: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("still running")
	}
	logged, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logged), "abort") || !strings.Contains(string(logged), "prompt") {
		t.Fatalf("log %s", logged)
	}
}

func TestRunTurnFailures(t *testing.T) {
	p, _, dir := newProvider(t)
	fake(t, p, "crash")
	err := p.RunTurn(context.Background(), chat.Turn{Cwd: dir, Text: "x"}, (&rec{}).events())
	if err == nil || !strings.Contains(err.Error(), "no provider configured") {
		t.Fatalf("crash: %v", err)
	}
	p.SetLookPath(func(string) (string, error) { return "", os.ErrNotExist })
	if err := p.RunTurn(context.Background(), chat.Turn{Cwd: dir, Text: "x"}, (&rec{}).events()); err != ErrNotInstalled {
		t.Fatalf("not installed: %v", err)
	}
}

func TestReply(t *testing.T) {
	for _, c := range []struct {
		d    *chat.Decision
		want string
	}{{nil, "reject"}, {&chat.Decision{Behavior: "allow"}, "once"}, {&chat.Decision{Behavior: "allow", UpdatedPermissions: json.RawMessage("[1]")}, "always"}, {&chat.Decision{Behavior: "deny", Message: "no"}, "reject"}} {
		if got, _ := Reply(c.d); got != c.want {
			t.Fatalf("%+v: %s", c.d, got)
		}
	}
}

// writeDB makes an opencode.db with the tables GodCLI reads.
func writeDB(t *testing.T, path, cwd string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"CREATE TABLE project (id TEXT PRIMARY KEY, worktree TEXT)",
		"CREATE TABLE session (id TEXT PRIMARY KEY, project_id TEXT, parent_id TEXT, directory TEXT, title TEXT, time_created INTEGER, time_updated INTEGER, time_archived INTEGER, model TEXT, agent TEXT)",
		"CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT)",
		"CREATE TABLE part (id TEXT PRIMARY KEY, message_id TEXT, session_id TEXT, time_created INTEGER, data TEXT)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec("INSERT INTO project VALUES ('p1', ?)", cwd)
	db.Exec("INSERT INTO session VALUES ('ses_a', 'p1', NULL, '', 'Rename the API', 1766140000000, 1766140100000, NULL, '{\"id\":\"gpt-5.6-terra\",\"providerID\":\"opencode\"}', 'build')")
	db.Exec("INSERT INTO session VALUES ('ses_child', 'p1', 'ses_a', ?, 'sub', 1766140000000, 1766140100000, NULL, '', '')", cwd)
	db.Exec("INSERT INTO session VALUES ('ses_arch', 'p1', NULL, ?, 'old', 1766140000000, 1766140100000, 1766140200000, '', '')", cwd)
	db.Exec("INSERT INTO session VALUES ('ses_fork', 'p1', NULL, ?, 'x (fork #2)', 1766140000000, 1766140100000, NULL, '', '')", cwd)
	db.Exec("INSERT INTO message VALUES ('m1', 'ses_a', 1766140000000, '{\"role\":\"user\"}')")
	db.Exec("INSERT INTO message VALUES ('m2', 'ses_a', 1766140050000, '{\"role\":\"assistant\",\"modelID\":\"m\",\"providerID\":\"p\"}')")
	db.Exec("INSERT INTO message VALUES ('m3', 'ses_a', 1766140060000, '{\"role\":\"assistant\",\"error\":{\"name\":\"APIError\",\"data\":{\"message\":\"rate limited\"}}}')")
	db.Exec("INSERT INTO part VALUES ('p1', 'm1', 'ses_a', 1, ?)", `{"type":"text","text":"\"Rename it\"\n\n<images_input>\n1. C:/x.png\n</images_input>"}`)
	db.Exec("INSERT INTO part VALUES ('p2', 'm2', 'ses_a', 2, ?)", `{"type":"reasoning","text":"hmm"}`)
	db.Exec("INSERT INTO part VALUES ('p3', 'm2', 'ses_a', 3, ?)", `{"type":"tool","tool":"bash","callID":"c1","state":{"status":"completed","input":{"command":"ls"},"output":"a.go"}}`)
	db.Exec("INSERT INTO part VALUES ('p4', 'm2', 'ses_a', 4, ?)", `{"type":"text","text":"Done"}`)
	db.Exec("INSERT INTO part VALUES ('p5', 'm2', 'ses_a', 5, ?)", `{"type":"step-finish"}`)
}

func TestSyncMirrorsSessions(t *testing.T) {
	p, cat, dir := newProvider(t)
	work := filepath.Join(dir, "work")
	os.MkdirAll(work, 0o700)
	writeDB(t, p.DBPath, work)
	ctx := context.Background()
	if n := p.Sync(ctx); n != 1 {
		t.Fatalf("wrote %d (only the main, live, non-fork session)", n)
	}
	if n := p.Sync(ctx); n != 0 {
		t.Fatalf("an unchanged database is not read again: %d", n)
	}
	ss, err := cat.Sessions(ctx, work, 10)
	if err != nil || len(ss) != 1 || ss[0].ID != "ses_a" || ss[0].Title != "Rename the API" || ss[0].Model != "opencode/gpt-5.6-terra" {
		t.Fatalf("sessions %+v %v", ss, err)
	}
	page, err := cat.Messages(ctx, "opencode", "ses_a", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range page.Messages {
		got = append(got, string(m.Kind)+":"+m.Content)
	}
	want := []string{"text:Rename it", "thinking:hmm", "tool_use:", "text:Done", "task_notification:"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
	if tr := page.Messages[2].ToolResult; tr == nil || tr.Content != "a.go" || page.Messages[4].Summary != "rate limited" {
		t.Fatalf("tool %+v / error %+v", page.Messages[2], page.Messages[4])
	}
}
