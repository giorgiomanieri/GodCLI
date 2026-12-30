package mcpsessions

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/hookcli"
)

func TestClaudeConfig(t *testing.T) {
	exe := "C:\\Program Files\\GodCLI\\godcli.exe"
	var cfg struct {
		MCPServers map[string]struct {
			Type, Command string
			Args          []string
		}
	}
	if err := json.Unmarshal(ClaudeConfig(exe), &cfg); err != nil {
		t.Fatal(err)
	}
	s, ok := cfg.MCPServers["godcli-sessions"]
	if !ok || s.Type != "stdio" || s.Command != exe || len(s.Args) != 1 || s.Args[0] != "mcp-sessions" {
		t.Fatalf("config: %+v", cfg)
	}
	dir := t.TempDir()
	path, err := WriteClaudeConfig(dir, exe)
	if err != nil || filepath.Dir(path) != dir {
		t.Fatal(path, err)
	}
	if b, _ := os.ReadFile(path); string(b) != string(ClaudeConfig(exe)) {
		t.Fatalf("written: %s", b)
	}
}

func TestCodexConfig(t *testing.T) {
	got := CodexConfig("C:\\Go \"x\"\\godcli.exe")
	want := []string{
		"mcp_servers.godcli_sessions.command=\"C:\\\\Go \\\"x\\\"\\\\godcli.exe\"",
		"mcp_servers.godcli_sessions.args=[\"mcp-sessions\", \"audio\"]",
		"mcp_servers.godcli_sessions.env_vars=[\"GODCLI_HOOK_URL\", \"GODCLI_HOOK_TOKEN\", \"GODCLI_TERMINAL_ID\"]",
		"mcp_servers.godcli_sessions.tool_timeout_sec=90",
		"mcp_servers.godcli_sessions.tools.list_sessions.approval_mode=\"approve\"",
		"mcp_servers.godcli_sessions.tools.open_session.approval_mode=\"approve\"",
		"mcp_servers.godcli_sessions.tools.create_nested_session.approval_mode=\"approve\"",
		"mcp_servers.godcli_sessions.tools.cloud_run.approval_mode=\"approve\"",
		"mcp_servers.godcli_sessions.tools.cloud_runs.approval_mode=\"approve\"",
		"mcp_servers.godcli_sessions.tools.answer_permission.approval_mode=\"approve\"",
		"mcp_servers.godcli_sessions.tools.listen_audio_file.approval_mode=\"approve\"",
		"mcp_servers.godcli_sessions.tools.listen_pc_audio.approval_mode=\"approve\"",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if s := tomlString("a\nb\x01"); s != "\"a\\nb\\"+"u0001\"" {
		t.Fatalf("control characters: %s", s)
	}
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{hookcli.EnvURL: "http://127.0.0.1:9/", hookcli.EnvToken: "${GODCLI_HOOK_TOKEN}", hookcli.EnvTerminalID: "t1"}
	s := FromEnv(func(k string) string { return env[k] })
	if s.URL != "http://127.0.0.1:9" || s.Token != "" || s.TerminalID != "t1" {
		t.Fatalf("%+v", s)
	}
}

type client struct {
	t   *testing.T
	in  *io.PipeWriter
	out *bufio.Scanner
}

func (c *client) send(line string) {
	c.t.Helper()
	if _, err := io.WriteString(c.in, line+"\n"); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) read() map[string]any {
	c.t.Helper()
	if !c.out.Scan() {
		c.t.Fatal("no answer")
	}
	var m map[string]any
	if err := json.Unmarshal(c.out.Bytes(), &m); err != nil || m["jsonrpc"] != "2.0" {
		c.t.Fatalf("bad answer %q", c.out.Text())
	}
	return m
}

func start(t *testing.T, s *Server) (*client, chan error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), inR, outW); outW.Close() }()
	t.Cleanup(func() { inW.Close() })
	return &client{t: t, in: inW, out: bufio.NewScanner(outR)}, done
}

func errCode(m map[string]any) float64 {
	e, _ := m["error"].(map[string]any)
	c, _ := e["code"].(float64)
	return c
}

func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	res, _ := m["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content: %v", m)
	}
	first, _ := content[0].(map[string]any)
	text, _ := first["text"].(string)
	if first["type"] != "text" {
		t.Fatalf("content type: %v", m)
	}
	return text, res["isError"] == true
}

func TestStdioServer(t *testing.T) {
	type got struct {
		path, token, ctype string
		body               map[string]any
	}
	calls := make(chan got, 4)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		calls <- got{r.URL.Path, r.Header.Get(hookcli.TokenHeader), r.Header.Get("Content-Type"), b}
		switch r.URL.Path {
		case "/api/hooks/mcp/list_projects":
			w.Write([]byte(`{"projects":[{"path":"D:\\x"}]}`))
		default:
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":"this is the session you run in","code":"SESSION_IS_CALLER"}`))
		}
	}))
	defer backend.Close()
	c, done := start(t, &Server{URL: backend.URL, Token: "secret-token", TerminalID: "term-1"})

	c.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`)
	m := c.read()
	res, _ := m["result"].(map[string]any)
	if m["id"] != 1.0 || res["protocolVersion"] != "2025-03-26" || res["capabilities"] == nil {
		t.Fatalf("initialize: %v", m)
	}
	c.send(`{"jsonrpc":"2.0","id":"a","method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if m := c.read(); m["id"] != "a" || m["result"].(map[string]any)["protocolVersion"] != protocolVersions[0] {
		t.Fatalf("unknown version: %v", m)
	}
	// Notifications get no answer: the next line read answers the ping.
	c.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	c.send(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if m := c.read(); m["id"] != 2.0 || m["result"] == nil {
		t.Fatalf("ping: %v", m)
	}
	c.send(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	res, _ = c.read()["result"].(map[string]any)
	if list, _ := res["tools"].([]any); len(list) != len(Tools) || len(Tools) != 12 {
		t.Fatalf("tools/list: %v", res)
	}
	c.send(`{"jsonrpc":"2.0","id":4,"method":"resources/list"}`)
	if m := c.read(); errCode(m) != codeMethodNotFound || m["id"] != 4.0 {
		t.Fatalf("unknown method: %v", m)
	}
	c.send(`{not json`)
	if m := c.read(); errCode(m) != codeParse || m["id"] != nil {
		t.Fatalf("parse error: %v", m)
	}
	c.send(`{"jsonrpc":"1.0","id":5,"method":"ping"}`)
	if m := c.read(); errCode(m) != codeInvalidRequest {
		t.Fatalf("invalid request: %v", m)
	}
	c.send(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"delete_everything","arguments":{}}}`)
	if m := c.read(); errCode(m) != codeInvalidParams {
		t.Fatalf("unknown tool: %v", m)
	}

	c.send(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_projects"}}`)
	m = c.read()
	g := <-calls
	if g.path != "/api/hooks/mcp/list_projects" || g.token != "secret-token" || g.ctype != "application/json" ||
		g.body["terminalId"] != "term-1" || g.body["arguments"] == nil {
		t.Fatalf("forwarded: %+v", g)
	}
	if text, isErr := toolText(t, m); m["id"] != 7.0 || isErr || !strings.Contains(text, `"projects"`) {
		t.Fatalf("tool result: %v", m)
	}

	c.send(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"open_session","arguments":{"provider":"claude","sessionId":"s","message":"hi"}}}`)
	m = c.read()
	g = <-calls
	args, _ := g.body["arguments"].(map[string]any)
	if text, isErr := toolText(t, m); args["sessionId"] != "s" || !isErr || !strings.Contains(text, "SESSION_IS_CALLER") {
		t.Fatalf("tool failure: %v", m)
	}

	c.in.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not end when stdin closed")
	}
}

func TestStdioWithoutGodCLI(t *testing.T) {
	c, _ := start(t, &Server{})
	c.send(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`)
	if _, isErr := toolText(t, c.read()); !isErr {
		t.Fatal("a call without GodCLI must fail")
	}
}

func TestStdioBackendDown(t *testing.T) {
	backend := httptest.NewServer(http.NotFoundHandler())
	url := backend.URL
	backend.Close()
	c, _ := start(t, &Server{URL: url, Token: "x"})
	c.send(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`)
	if text, isErr := toolText(t, c.read()); !isErr || strings.Contains(text, "x\"") {
		t.Fatalf("server down: %s", text)
	}
}
