package mcpsessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/mcpbrowser"
)

// ServerName is the name the CLIs know the server by (Codex's keys take no hyphen).
const (
	ServerName      = "godcli-sessions"
	codexServerName = "godcli_sessions"
	// Subcommand is the argument that runs the server: "godcli mcp-sessions".
	Subcommand = "mcp-sessions"
)

// browserOn adds GodCLI's browser MCP server (package mcpbrowser) to the configs.
var browserOn atomic.Bool

// SetBrowser adds or removes the browser MCP server ("godcli mcp-browser") in the
// configs made from now on (the browser block calls it when its setting changes).
func SetBrowser(on bool) { browserOn.Store(on) }

// BrowserOn reports whether the sessions get the browser MCP server.
func BrowserOn() bool { return browserOn.Load() }

// ClaudeConfig is the file passed to claude --mcp-config. Claude Code gives its
// stdio servers its own environment, so the GODCLI_ variables reach the server.
func ClaudeConfig(exe string) []byte {
	servers := map[string]any{
		ServerName: map[string]any{"type": "stdio", "command": exe, "args": []string{Subcommand}},
	}
	if browserOn.Load() {
		servers[mcpbrowser.ServerName] = map[string]any{"type": "stdio", "command": exe, "args": []string{mcpbrowser.Subcommand}}
	}
	out, _ := json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
	return out
}

// WriteClaudeConfig writes ClaudeConfig to dir and returns its path.
func WriteClaudeConfig(dir, exe string) (string, error) {
	path := filepath.Join(dir, "mcp-sessions.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, ClaudeConfig(exe), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// CodexConfig are the "key=value" overrides passed to codex as -c. Codex gives
// a stdio server only the variables named in env_vars.
func CodexConfig(exe string) []string {
	p := "mcp_servers." + codexServerName + "."
	env := tomlArray([]string{hookcli.EnvURL, hookcli.EnvToken, hookcli.EnvTerminalID})
	out := []string{
		p + "command=" + tomlString(exe),
		p + "args=" + tomlArray([]string{Subcommand, audioArg}),
		p + "env_vars=" + env,
		// open_session may wait up to a minute for the other session to start.
		p + "tool_timeout_sec=90",
	}
	// A permission mode of GodCLI's runs Codex with approval_policy=never, which refuses a
	// tool that would ask: these, to reach another session or
	// the cloud machine the user turned on, or to answer for a nested session (the server
	// checks it is), or to listen, are approved beforehand.
	for _, tool := range []string{"list_sessions", "open_session", "create_nested_session", "cloud_run", "cloud_runs", "answer_permission", "listen_audio_file", "listen_pc_audio"} {
		out = append(out, p+"tools."+tool+".approval_mode="+tomlString("approve"))
	}
	if browserOn.Load() {
		b := "mcp_servers." + mcpbrowser.CodexName + "."
		out = append(out,
			b+"command="+tomlString(exe),
			b+"args="+tomlArray([]string{mcpbrowser.Subcommand}),
			b+"env_vars="+env,
			// A page may take its time to load, then to show what is awaited.
			b+"tool_timeout_sec=120",
		)
		// Approved beforehand, for the same reason as above: what may be done in the person's Chrome
		// is asked, when it is, by the extension.
		for _, tool := range mcpbrowser.Tools {
			out = append(out, b+"tools."+tool.Name+".approval_mode="+tomlString("approve"))
		}
	}
	return out
}

// tomlString is s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString("\\\"")
		case r == '\\':
			b.WriteString("\\\\")
		case r == '\n':
			b.WriteString("\\n")
		case r == '\r':
			b.WriteString("\\r")
		case r == '\t':
			b.WriteString("\\t")
		case r < 0x20 || r == 0x7f:
			b.WriteString("\\u00")
			b.WriteByte("0123456789abcdef"[r>>4])
			b.WriteByte("0123456789abcdef"[r&0xf])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlArray(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = tomlString(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
