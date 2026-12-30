package mcpbrowser_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/mcpbrowser"
	"github.com/giorgiomanieri/godcli/internal/mcpsessions"
)

// syncBuf is an output the test can read while the server writes to it.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// run sends lines and keeps the input open until want answers came (closing it cancels the calls).
func run(t *testing.T, s *mcpbrowser.Server, want int, lines ...string) []map[string]any {
	t.Helper()
	pr, pw := io.Pipe()
	out := &syncBuf{}
	done := make(chan struct{})
	go func() {
		s.Serve(context.Background(), pr, out)
		close(done)
	}()
	pw.Write([]byte(strings.Join(lines, "\n") + "\n"))
	deadline := time.Now().Add(10 * time.Second)
	for strings.Count(out.String(), "\n") < want && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	pw.Close()
	<-done
	var res []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("bad line %q", l)
		}
		res = append(res, m)
	}
	return res
}

func TestProtocol(t *testing.T) {
	s := &mcpbrowser.Server{}
	res := run(t, s, 5,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"browser_nope"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"browser_list_sessions"}}`,
		`not json`,
	)
	if len(res) != 5 {
		t.Fatalf("answers: %v", res)
	}
	// Tool calls answer when they are done: find each answer by its id.
	byID := map[float64]map[string]any{}
	for _, r := range res {
		id, _ := r["id"].(float64)
		byID[id] = r
	}
	res = []map[string]any{byID[1], byID[2], byID[3], byID[4], byID[0]}
	init := res[0]["result"].(map[string]any)
	if init["protocolVersion"] != "2024-11-05" || init["serverInfo"].(map[string]any)["name"] != mcpbrowser.ServerName {
		t.Fatalf("initialize: %v", init)
	}
	tools := res[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 15 {
		t.Fatalf("%d tools", len(tools))
	}
	if res[2]["error"] == nil {
		t.Fatal("unknown tool accepted")
	}
	// Not started by GodCLI: a tool error, no crash.
	if r := res[3]["result"].(map[string]any); r["isError"] != true {
		t.Fatalf("without GodCLI: %v", r)
	}
	if res[4]["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Fatalf("parse error: %v", res[4])
	}
}

// picture is a PNG of one pixel.
const picture = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func TestCallForwardsAndShowsTheImage(t *testing.T) {
	var got struct {
		path, token string
		body        map[string]any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.token = r.URL.Path, r.Header.Get(hookcli.TokenHeader)
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got.body)
		if strings.HasSuffix(r.URL.Path, "browser_snapshot") {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"no such browser session","code":"SESSION_NOT_FOUND"}`))
			return
		}
		w.Write([]byte(`{"text":"{\"url\":\"https://x\"}","image":{"data":"` + picture + `","mimeType":"image/png"}}`))
	}))
	defer srv.Close()
	s := mcpbrowser.FromEnv(func(k string) string {
		return map[string]string{hookcli.EnvURL: srv.URL + "/", hookcli.EnvToken: "tok", hookcli.EnvTerminalID: "t1"}[k]
	})
	res := run(t, s, 1,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"browser_take_screenshot","arguments":{"sessionId":"b0123456789ab"}}}`,
	)
	if got.path != mcpbrowser.Path+"browser_take_screenshot" || got.token != "tok" || got.body["terminalId"] != "t1" {
		t.Fatalf("forwarded: %+v %v", got, res)
	}
	content := res[0]["result"].(map[string]any)["content"].([]any)
	if len(content) != 2 || content[0].(map[string]any)["type"] != "image" || content[0].(map[string]any)["data"] != picture || content[1].(map[string]any)["type"] != "text" {
		t.Fatalf("content: %v", content)
	}
	res = run(t, s, 1, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"browser_snapshot","arguments":{"sessionId":"b0123456789ab"}}}`)
	r := res[0]["result"].(map[string]any)
	if r["isError"] != true || !strings.Contains(r["content"].([]any)[0].(map[string]any)["text"].(string), "SESSION_NOT_FOUND") {
		t.Fatalf("error: %v", r)
	}
}

func TestUnexpandedVariablesCountAsUnset(t *testing.T) {
	s := mcpbrowser.FromEnv(func(k string) string { return "$" + "{" + k + "}" })
	if s.URL != "" || s.Token != "" {
		t.Fatalf("%+v", s)
	}
}

func TestConfigHasTheBrowserOnlyWhenOn(t *testing.T) {
	exe := `C:\GodCLI\godcli.exe`
	defer mcpsessions.SetBrowser(false)
	for _, on := range []bool{false, true} {
		mcpsessions.SetBrowser(on)
		var cfg struct {
			MCPServers map[string]struct {
				Command string
				Args    []string
			}
		}
		if err := json.Unmarshal(mcpsessions.ClaudeConfig(exe), &cfg); err != nil {
			t.Fatal(err)
		}
		b, has := cfg.MCPServers[mcpbrowser.ServerName]
		if has != on || (on && (b.Command != exe || len(b.Args) != 1 || b.Args[0] != mcpbrowser.Subcommand)) {
			t.Fatalf("claude, on=%v: %+v", on, cfg)
		}
		if _, ok := cfg.MCPServers[mcpsessions.ServerName]; !ok {
			t.Fatal("the sessions server went away")
		}
		codex := strings.Join(mcpsessions.CodexConfig(exe), "\n")
		if strings.Contains(codex, "mcp_servers."+mcpbrowser.CodexName+".args=[\""+mcpbrowser.Subcommand+"\"]") != on {
			t.Fatalf("codex, on=%v: %s", on, codex)
		}
	}
}
