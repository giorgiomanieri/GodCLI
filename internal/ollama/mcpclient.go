package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// A small MCP client (JSON-RPC 2.0 over stdio or Streamable HTTP): initialize, tools/list
// and tools/call, all the local agent needs to use the servers the main agent lends it.

const mcpProtocol = "2025-06-18"

// mcpTool is one tool a server offers.
type mcpTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// mcpClient talks to one server.
type mcpClient struct {
	name string
	// stdio
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan []byte
	// http
	url     string
	headers map[string]string
	session string

	mu     sync.Mutex
	nextID int
}

// connectMCP starts or reaches a server and initializes it.
func connectMCP(ctx context.Context, s agentcfg.MCPLaunch, dir string) (*mcpClient, error) {
	c := &mcpClient{name: s.Name}
	switch s.Transport {
	case "http":
		c.url, c.headers = s.URL, s.Headers
	default:
		cmd := exec.Command(s.Command, s.Args...)
		gitcli.HideWindow(cmd)
		cmd.Dir = dir
		cmd.Env = os.Environ()
		for k, v := range s.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("%s does not start: %w", s.Name, err)
		}
		c.cmd, c.stdin, c.lines = cmd, in, make(chan []byte, 64)
		go func() {
			sc := bufio.NewScanner(out)
			sc.Buffer(make([]byte, 64<<10), 32<<20)
			for sc.Scan() {
				c.lines <- append([]byte(nil), sc.Bytes()...)
			}
			close(c.lines)
		}()
	}
	ictx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if _, err := c.call(ictx, "initialize", map[string]any{
		"protocolVersion": mcpProtocol, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "godcli-local-agent", "version": "1"},
	}); err != nil {
		c.Close()
		return nil, fmt.Errorf("%s: %w", s.Name, err)
	}
	_ = c.notify(ictx, "notifications/initialized")
	return c, nil
}

// Close stops a stdio server.
func (c *mcpClient) Close() {
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.stdin.Close()
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
}

func (c *mcpClient) tools(ctx context.Context) ([]mcpTool, error) {
	var all []mcpTool
	cursor := ""
	for i := 0; i < 20; i++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var r struct {
			Tools      []mcpTool `json:"tools"`
			NextCursor string    `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Tools...)
		if r.NextCursor == "" {
			break
		}
		cursor = r.NextCursor
	}
	return all, nil
}

// callTool runs a tool and returns its text (pictures are named, not sent).
func (c *mcpClient) callTool(ctx context.Context, name string, args json.RawMessage) (string, bool, error) {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", true, err
	}
	var r struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
		} `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
		IsError    bool            `json:"isError"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return string(raw), false, nil
	}
	var b strings.Builder
	for _, p := range r.Content {
		switch p.Type {
		case "text":
			b.WriteString(p.Text)
		default:
			fmt.Fprintf(&b, "[%s %s non mostrato]", p.Type, p.MimeType)
		}
		b.WriteByte('\n')
	}
	if b.Len() == 0 && len(r.Structured) > 0 {
		b.Write(r.Structured)
	}
	return strings.TrimSpace(b.String()), r.IsError, nil
}

func (c *mcpClient) notify(ctx context.Context, method string) error {
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	if c.url != "" {
		_, err := c.post(ctx, msg, nil)
		return err
	}
	return c.write(msg)
}

func (c *mcpClient) write(msg []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.stdin.Write(append(msg, '\n'))
	return err
}

func (c *mcpClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	want := fmt.Sprint(id)
	var resp *rpcResponse
	var err error
	if c.url != "" {
		resp, err = c.post(ctx, msg, &want)
	} else {
		if err = c.write(msg); err == nil {
			resp, err = c.read(ctx, want)
		}
	}
	if err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, errors.New(resp.Error.Message)
	}
	return resp.Result, nil
}

// read waits on stdout for the response with id want (requests from the server get an error).
func (c *mcpClient) read(ctx context.Context, want string) (*rpcResponse, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok := <-c.lines:
			if !ok {
				return nil, errors.New("the server closed")
			}
			var m struct {
				rpcResponse
				Method string `json:"method"`
			}
			if json.Unmarshal(line, &m) != nil {
				continue
			}
			if m.Method != "" {
				if len(m.ID) > 0 { // a request from the server: not supported
					reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "not supported"}})
					_ = c.write(reply)
				}
				continue
			}
			if string(m.ID) == want {
				r := m.rpcResponse
				return &r, nil
			}
		}
	}
}

// post sends one message over Streamable HTTP; the answer is JSON or an event stream.
func (c *mcpClient) post(ctx context.Context, msg []byte, want *string) (*rpcResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(msg))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpProtocol)
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if s := res.Header.Get("Mcp-Session-Id"); s != "" {
		c.session = s
	}
	if res.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		return nil, fmt.Errorf("HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	if want == nil {
		return nil, nil
	}
	pick := func(data []byte) *rpcResponse {
		var r rpcResponse
		if json.Unmarshal(data, &r) == nil && string(r.ID) == *want {
			return &r
		}
		return nil
	}
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 64<<10), 32<<20)
		var data bytes.Buffer
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
				continue
			}
			if line == "" && data.Len() > 0 {
				if r := pick(data.Bytes()); r != nil {
					return r, nil
				}
				data.Reset()
			}
		}
		if r := pick(data.Bytes()); r != nil {
			return r, nil
		}
		return nil, errors.New("no answer in the event stream")
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if r := pick(b); r != nil {
		return r, nil
	}
	return nil, errors.New("unexpected answer")
}
