// Package localagent runs one task on Strata's own agent (the DeepSeek Harness that ships
// with Strata Desktop) against the local Strata server, and returns its final answer.
// It is what the MCP tool local_agent calls, so any agent GodCLI starts can hand work
// to an open-weight model running on this computer.
package localagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// Timeout bounds one task: a local model reads and writes slowly.
const Timeout = 30 * time.Minute

// ErrNoHarness says Strata Desktop, which carries the agent, is not installed.
var ErrNoHarness = errors.New("Strata's agent is not installed: install Strata Desktop (it carries the DeepSeek Harness)")

// harness finds Strata Desktop's Node and the Harness CLI.
func harness() (node, bin string, err error) {
	dirs := []string{}
	if d := os.Getenv("STRATA_HARNESS_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		dirs = append(dirs, filepath.Join(la, "Programs", "Strata", "harness"))
	}
	for _, d := range dirs {
		b := filepath.Join(d, "lib", "bin.js")
		if _, err := os.Stat(b); err != nil {
			continue
		}
		n := filepath.Join(filepath.Dir(d), "node", "node.exe")
		if _, err := os.Stat(n); err != nil {
			if n, err = exec.LookPath("node"); err != nil {
				return "", "", ErrNoHarness
			}
		}
		return n, b, nil
	}
	return "", "", ErrNoHarness
}

// patch points the Harness's model at the local server.
func patch(url, model string, window int) string {
	q := func(s string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"` }
	return fmt.Sprintf(`# Written by GodCLI: the Harness answers with the local Strata server.
- id: llm-pi-ai
  config:
    providers:
      strata-local:
        displayName: Strata (local)
        api: openai-completions
        baseURL: %s
        apiKeyEnv: STRATA_LOCAL_KEY_0
        streamIdleTimeoutMs: 3600000
        compat:
          supportsStore: false
        models:
          - id: %s
            name: %s
            contextWindow: %d
            maxTokens: %d
            input: [text]
            reasoning: true
- id: agent-default-model
  config:
    provider: strata-local
    model: %s
`, q(strings.TrimRight(url, "/")+"/v1"), q(model), q(model), window, max(4096, window/4), q(model))
}

// mcpPatch adds one dsh-mcp-client plugin per server; its tools reach the model as
// mcp__<server>__<tool>. Values are written as JSON, which YAML reads as it is.
func mcpPatch(servers []agentcfg.MCPLaunch) string {
	if len(servers) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("- insert:\n")
	for i, s := range servers {
		cfg := map[string]any{"serverName": s.Name, "failOnStartupError": false}
		if s.Transport == "http" {
			cfg["transport"], cfg["url"] = "streamable-http", s.URL
			if len(s.Headers) > 0 {
				cfg["headers"] = s.Headers
			}
		} else {
			cfg["transport"], cfg["command"] = "stdio", s.Command
			if len(s.Args) > 0 {
				cfg["args"] = s.Args
			}
			if len(s.Env) > 0 {
				cfg["env"] = s.Env
			}
		}
		js, _ := json.Marshal(cfg)
		fmt.Fprintf(&b, "    - id: godcli-mcp-%d\n      name: '@deepseek-ai/dsh-mcp-client'\n      config: %s\n", i, js)
	}
	return b.String()
}

// Harness is a ready Harness launch: the program, its first arguments (the CLI and the
// profile patch) and the environment. Close removes the patch file.
type Harness struct {
	Node    string
	Args    []string
	Env     []string
	Model   string
	cleanup func()
}

// Close removes what Prepare wrote.
func (h *Harness) Close() {
	if h.cleanup != nil {
		h.cleanup()
	}
}

// Prepare finds the Harness and the local server and writes the profile patch.
// write lets the agent change files inside its folder; otherwise it only reads.
// servers are MCP servers the agent may use during this run (nil: none).
func Prepare(ctx context.Context, write bool, servers []agentcfg.MCPLaunch) (*Harness, error) {
	node, bin, err := harness()
	if err != nil {
		return nil, err
	}
	url, key, model, window, err := agentcfg.StrataLocal(ctx)
	if err != nil {
		return nil, fmt.Errorf("the local Strata server is not running: start it (Settings, Agents, Strata, or strata launch), then try again (%v)", err)
	}
	f, err := os.CreateTemp("", "godcli-local-agent-*.patch.yml")
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(patch(url, model, window) + mcpPatch(servers)); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	f.Close()
	mode := "read-only"
	if write {
		mode = "workspace-write"
	}
	name := f.Name()
	return &Harness{
		Node:    node,
		Args:    []string{bin, "--profile", "headless", "--patch", name},
		Env:     append(os.Environ(), "STRATA_LOCAL_KEY_0="+key, "DSH_PERMISSION_MODE="+mode, "DSH_TELEMETRY_DISABLED=1"),
		Model:   model,
		cleanup: func() { os.Remove(name) },
	}, nil
}

// Version is the installed Harness's version, empty when it is not installed.
func Version() string {
	_, bin, err := harness()
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(bin)), "package.json"))
	if err != nil {
		return "?"
	}
	var p struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Version == "" {
		return "?"
	}
	return p.Version
}

// Run answers task in dir and returns the final answer. progress, when not nil, gets each
// run event the Harness writes (see Event).
func Run(ctx context.Context, dir, task string, write bool, servers []agentcfg.MCPLaunch, progress func(Event)) (string, error) {
	h, err := Prepare(ctx, write, servers)
	if err != nil {
		return "", err
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.Node, append(h.Args, "--json", "-")...)
	gitcli.HideWindow(cmd)
	cmd.Dir = dir
	cmd.Env = h.Env
	cmd.Stdin = strings.NewReader(task)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	final, text := "", ""
	failed := ""
	ReadEvents(out, func(e Event) {
		switch e.Type {
		case "final":
			final = e.Text
		case "text":
			text = e.Text
		case "error":
			failed = e.Text
		}
		if progress != nil {
			progress(e)
		}
	})
	if err := cmd.Wait(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("the local agent did not finish within %v", Timeout)
		}
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		if failed != "" {
			msg = failed
		}
		return "", fmt.Errorf("the local agent failed: %v %s", err, msg)
	}
	ans := strings.TrimSpace(final)
	if ans == "" {
		ans = strings.TrimSpace(text)
	}
	if ans == "" {
		return "", errors.New("the local agent gave no answer")
	}
	return ans, nil
}

// Event is one line of the Harness's --json output.
type Event struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId,omitempty"`
	Phase     string          `json:"phase,omitempty"`
	Text      string          `json:"text,omitempty"`
	CallID    string          `json:"callId,omitempty"`
	Tool      string          `json:"tool,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Status    string          `json:"status,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Message   string          `json:"message,omitempty"`
}

// ReadEvents calls f for each JSON line of r until it ends; other lines are skipped.
func ReadEvents(r io.Reader, f func(Event)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Type != "" {
			if e.Type == "error" && e.Text == "" {
				e.Text = e.Message
			}
			f(e)
		}
	}
}

// ResultText is a tool result as text.
func ResultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// Model names the model the local server serves now, empty when it is not running.
func Model(ctx context.Context) string {
	_, _, m, _, err := agentcfg.StrataLocal(ctx)
	if err != nil {
		return ""
	}
	return m
}
