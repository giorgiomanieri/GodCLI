package cursor

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// The test binary is also the fake cursor-agent.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_CURSOR"); mode != "" {
		fakeCursor(mode)
		return
	}
	os.Exit(m.Run())
}

func fakeCursor(mode string) {
	args := os.Args[1:]
	_ = os.WriteFile(os.Getenv("FAKE_CURSOR_ARGS"), []byte(strings.Join(args, "\x00")), 0o600)
	id := "11111111-2222-3333-4444-555555555555"
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--resume="); ok {
			id = v
		}
	}
	switch mode {
	case "trust":
		if !slices.Contains(args, "--trust") {
			fmt.Fprintln(os.Stderr, "Workspace Trust Required: pass --trust, --yolo, or -f")
			os.Exit(1)
		}
	case "fail":
		fmt.Fprintln(os.Stderr, "\x1b[31mNot logged in\x1b[0m")
		os.Exit(1)
	}
	fmt.Println(`{"type":"system","subtype":"init","session_id":"` + id + `","model":"auto"}`)
	if mode == "sleep" {
		time.Sleep(time.Minute)
	}
	fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"Working on it"}]}}`)
	fmt.Println(`{"type":"tool_call","subtype":"started","tool_call":{"shellToolCall":{"args":{"command":"ls"}}}}`)
	fmt.Println("not json")
	fmt.Println(`{"type":"result","subtype":"success","result":"All done","is_error":false}`)
}

func hexID(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// writeStore makes a store.db like Cursor's: message blobs and a node naming them in order.
func writeStore(t *testing.T, path string, msgs []string, model string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{"CREATE TABLE blobs (id TEXT PRIMARY KEY, data BLOB)", "CREATE TABLE meta (key TEXT PRIMARY KEY, value BLOB)"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	meta, _ := json.Marshal(map[string]string{"lastUsedModel": model})
	db.Exec("INSERT INTO meta VALUES ('0', ?)", hex.EncodeToString(meta))
	// Stored in reverse: only the node gives the order.
	var ids [][]byte
	for i := len(msgs) - 1; i >= 0; i-- {
		id := hexID([]byte(msgs[i]))
		db.Exec("INSERT INTO blobs VALUES (?, ?)", id, []byte(msgs[i]))
	}
	for _, m := range msgs {
		raw, _ := hex.DecodeString(hexID([]byte(m)))
		ids = append(ids, raw)
	}
	root := []byte{0x08, 0x01}
	rootID := hexID(root)
	db.Exec("INSERT INTO blobs VALUES (?, ?)", rootID, root)
	node := []byte{0x0a, 0x20}
	rootRaw, _ := hex.DecodeString(rootID)
	node = append(node, rootRaw...)
	for _, id := range ids {
		node = append(append(node, 0x12, 0x20), id...)
	}
	db.Exec("INSERT INTO blobs VALUES (?, ?)", hexID(node), node)
}

var sample = []string{
	`{"role":"system","content":"You are Cursor"}`,
	`{"role":"user","content":[{"type":"text","text":"<user_info>os: windows</user_info>"},{"type":"text","text":"<timestamp>now</timestamp><user_query>Fix the bug\nplease\n\n<images_input>\nThe user attached 1 image(s).\n1. C:\\img\\a.png (original name: a.png)\n</images_input></user_query>"}]}`,
	`{"role":"assistant","content":[{"type":"reasoning","text":"thinking..."},{"type":"text","text":"Let me look"},{"type":"tool-call","toolCallId":"c1","toolName":"ApplyPatch","args":"{\"path\":\"a.go\"}"}]}`,
	`{"role":"tool","content":[{"type":"tool-result","toolCallId":"c1","result":"patched"}]}`,
	`{"message":{"role":"assistant","content":["Fixed", "it"]}}`,
}

func TestReadStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.db")
	writeStore(t, path, sample, "gpt-5.5")
	c, err := ReadStore(context.Background(), path, time.Unix(1766140000, 0), "s1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Model != "gpt-5.5" || c.Title != "Fix the bug" {
		t.Fatalf("model %q title %q", c.Model, c.Title)
	}
	var kinds []string
	for _, m := range c.Messages {
		kinds = append(kinds, string(m.Kind)+":"+m.Role)
	}
	want := []string{"text:user", "thinking:assistant", "text:assistant", "tool_use:assistant", "text:assistant"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("kinds %v", kinds)
	}
	u := c.Messages[0]
	if u.Content != "Fix the bug\nplease" || len(u.Images) != 1 || u.Images[0].Path != "C:/img/a.png" {
		t.Fatalf("user %+v", u)
	}
	tool := c.Messages[3]
	if tool.ToolName != "Edit" || tool.ToolResult == nil || tool.ToolResult.Content != "patched" || string(tool.ToolInput) != `{"path":"a.go"}` {
		t.Fatalf("tool %+v", tool)
	}
	if c.Messages[4].Content != "Fixed\nit" {
		t.Fatalf("alternate shape %q", c.Messages[4].Content)
	}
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
	home := filepath.Join(dir, "home")
	return New(home, db, cat), cat, dir
}

func TestSyncFindsTheFolderByItsHash(t *testing.T) {
	p, cat, dir := newProvider(t)
	work := filepath.Join(dir, "work")
	os.MkdirAll(work, 0o700)
	// Cursor's project folder names the workspace.
	logDir := filepath.Join(p.Home, ".cursor", "projects", "work-slug")
	os.MkdirAll(logDir, 0o700)
	os.WriteFile(filepath.Join(logDir, "worker.log"), []byte("start\nworkspacePath="+work+"\n"), 0o600)
	id := "aaaaaaaa-0000-0000-0000-000000000001"
	writeStore(t, filepath.Join(p.chatsDir(), folderHash(work), id, "store.db"), sample, "auto")
	// A chat of an unknown folder is skipped; a bad id too.
	writeStore(t, filepath.Join(p.chatsDir(), folderHash("Z:\\nowhere"), "bbbbbbbb-0000-0000-0000-000000000002", "store.db"), sample, "auto")
	os.MkdirAll(filepath.Join(p.chatsDir(), folderHash(work), "..bad"), 0o700)
	ctx := context.Background()
	if n := p.Sync(ctx); n != 1 {
		t.Fatalf("wrote %d mirrors", n)
	}
	if n := p.Sync(ctx); n != 0 {
		t.Fatalf("an unchanged chat is not written again: %d", n)
	}
	ss, err := cat.Sessions(ctx, work, 10)
	if err != nil || len(ss) != 1 || ss[0].ID != id || ss[0].Provider != "cursor" || ss[0].Title != "Fix the bug" {
		t.Fatalf("sessions %+v %v", ss, err)
	}
	page, err := cat.Messages(ctx, "cursor", id, 50, 0)
	if err != nil || len(page.Messages) != 5 {
		t.Fatalf("page %d %v", len(page.Messages), err)
	}
}

type recorder struct {
	mu       sync.Mutex
	started  []string
	tools    []string
	texts    []string
	startedC chan string
}

func (r *recorder) events() chat.TurnEvents {
	r.startedC = make(chan string, 4)
	return chat.TurnEvents{
		Started:  func(id string) { r.mu.Lock(); r.started = append(r.started, id); r.mu.Unlock(); r.startedC <- id },
		Activity: func(tool string) { r.mu.Lock(); r.tools = append(r.tools, tool); r.mu.Unlock() },
		Text:     func(s string) { r.mu.Lock(); r.texts = append(r.texts, s); r.mu.Unlock() },
		Permission: func(context.Context, chat.PermissionRequest) *chat.Decision {
			return nil
		},
	}
}

func fakeCLI(t *testing.T, p *Provider, mode string) string {
	exe, _ := os.Executable()
	p.SetLookPath(func(name string) (string, error) {
		if name != Binary {
			return "", os.ErrNotExist
		}
		return exe, nil
	})
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_CURSOR", mode)
	t.Setenv("FAKE_CURSOR_ARGS", argsFile)
	return argsFile
}

func TestRunTurnNewSession(t *testing.T) {
	p, _, dir := newProvider(t)
	argsFile := fakeCLI(t, p, "ok")
	r := &recorder{}
	err := p.RunTurn(context.Background(), chat.Turn{Cwd: dir, Text: "hello\nworld", Model: "gpt-5.5"}, r.events())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.started) != 1 || r.started[0] != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("started %v", r.started)
	}
	if r.texts[len(r.texts)-1] != "All done" || !slices.Contains(r.tools, "shell") {
		t.Fatalf("texts %v tools %v", r.texts, r.tools)
	}
	args, _ := os.ReadFile(argsFile)
	got := strings.Split(string(args), "\x00")
	want := []string{"-p", "hello\nworld", "--model", "gpt-5.5", "--output-format", "stream-json"}
	if !slices.Equal(got, want) {
		t.Fatalf("args %q", got)
	}
	if rec := p.recorded(context.Background()); rec[r.started[0]].cwd != dir {
		t.Fatalf("the new session's folder is recorded: %+v", rec)
	}
}

func TestRunTurnResumeAndTrust(t *testing.T) {
	p, _, dir := newProvider(t)
	argsFile := fakeCLI(t, p, "trust")
	r := &recorder{}
	id := "99999999-2222-3333-4444-555555555555"
	if err := p.RunTurn(context.Background(), chat.Turn{SessionID: id, Cwd: dir, Text: "go on"}, r.events()); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(argsFile)
	got := strings.Split(string(args), "\x00")
	if got[0] != "--resume="+id || got[len(got)-1] != "--trust" {
		t.Fatalf("args %q", got)
	}
}

func TestRunTurnErrorsAndStop(t *testing.T) {
	p, _, dir := newProvider(t)
	fakeCLI(t, p, "fail")
	err := p.RunTurn(context.Background(), chat.Turn{Cwd: dir, Text: "x"}, (&recorder{}).events())
	if err == nil || !strings.Contains(err.Error(), "Not logged in") || strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("error %v", err)
	}
	fakeCLI(t, p, "sleep")
	ctx, cancel := context.WithCancel(context.Background())
	r := &recorder{}
	ev := r.events()
	done := make(chan error, 1)
	go func() { done <- p.RunTurn(ctx, chat.Turn{Cwd: dir, Text: "x"}, ev) }()
	select {
	case <-r.startedC:
	case <-time.After(20 * time.Second):
		t.Fatal("never started")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a stop is not an error: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the stopped turn kept running")
	}
	p.SetLookPath(func(string) (string, error) { return "", os.ErrNotExist })
	if err := p.RunTurn(context.Background(), chat.Turn{Cwd: dir, Text: "x"}, r.events()); err != ErrNotInstalled {
		t.Fatalf("not installed: %v", err)
	}
}

func TestArgsFlattenForShims(t *testing.T) {
	got := Args(chat.Turn{Text: "a\nb", Model: "auto"}, false, true)
	if !slices.Equal(got, []string{"-p", "a b", "--output-format", "stream-json"}) {
		t.Fatalf("%q", got)
	}
	_ = transcript.ProviderCursor
}
