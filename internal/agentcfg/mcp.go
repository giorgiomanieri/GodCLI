package agentcfg

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// KV is one variable or header; Value is masked in what the server sends.
type KV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// MCPServer is one MCP server as the interface shows it: secrets masked.
type MCPServer struct {
	Name      string   `json:"name"`
	Scope     string   `json:"scope"`     // user | project
	Transport string   `json:"transport"` // stdio | http | sse
	Command   string   `json:"command,omitempty"`
	Args      []string `json:"args,omitempty"`
	Env       []KV     `json:"env,omitempty"`
	URL       string   `json:"url,omitempty"`
	Headers   []KV     `json:"headers,omitempty"`
	// BearerTokenEnv is the variable Codex reads the token from (its name only).
	BearerTokenEnv string `json:"bearerTokenEnv,omitempty"`
	Enabled        bool   `json:"enabled"`
	CanToggle      bool   `json:"canToggle"`
}

// MCPList is what GET .../mcp answers.
type MCPList struct {
	Account string      `json:"account"`
	Servers []MCPServer `json:"servers"`
	// Files are where the servers are written, by scope.
	Files map[string]string `json:"files"`
}

// MCPInput adds a server.
type MCPInput struct {
	Scope     string            `json:"scope"`
	Project   string            `json:"project"`
	Name      string            `json:"name"`
	Transport string            `json:"transport"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
}

const masked = "••••••"

var (
	secretWord = regexp.MustCompile(`(?i)(token|key|secret|passw|auth|bearer|credential|cookie|session)`)
	envName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	headerName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_\x60|~-]{1,128}$")
	mcpName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

func maskKVs(m map[string]any) []KV {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]KV, 0, len(keys))
	for _, k := range keys {
		v := ""
		if s, ok := m[k].(string); ok && s != "" {
			v = masked
		}
		out = append(out, KV{Key: k, Value: v})
	}
	return out
}

// maskArgs hides values that look like secrets: "--token=x", or the word after "--api-key".
func maskArgs(args []string) []string {
	out := make([]string, len(args))
	hideNext := false
	for i, a := range args {
		switch {
		case hideNext:
			out[i], hideNext = masked, false
		case strings.HasPrefix(a, "-") && strings.Contains(a, "=") && secretWord.MatchString(a[:strings.Index(a, "=")]):
			out[i] = a[:strings.Index(a, "=")+1] + masked
		case strings.HasPrefix(a, "-") && secretWord.MatchString(a):
			out[i], hideNext = a, true
		case strings.Contains(a, "=") && !strings.ContainsAny(a, "/\\") && secretWord.MatchString(a[:strings.Index(a, "=")]):
			out[i] = a[:strings.Index(a, "=")+1] + masked
		default:
			out[i] = maskURL(a)
		}
	}
	return out
}

// maskURL hides a password in the address and query values named like secrets.
func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
	}
	q := u.Query()
	changed := false
	for k := range q {
		if secretWord.MatchString(k) {
			q.Set(k, "xxxxx")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return strings.ReplaceAll(u.String(), "xxxxx", masked)
}

func strList(v any) []string {
	arr, _ := v.([]any)
	out := []string{}
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func strMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// fromClaude turns one entry of mcpServers into a server.
func fromClaude(name, scope string, raw json.RawMessage) MCPServer {
	var e map[string]any
	_ = json.Unmarshal(raw, &e)
	srv := MCPServer{Name: name, Scope: scope, Enabled: true}
	typ, _ := e["type"].(string)
	srv.URL, _ = e["url"].(string)
	switch {
	case typ == "sse":
		srv.Transport = "sse"
	case typ == "http" || typ == "streamable-http" || (typ == "" && srv.URL != ""):
		srv.Transport = "http"
	default:
		srv.Transport = "stdio"
	}
	srv.Command, _ = e["command"].(string)
	srv.Args = maskArgs(strList(e["args"]))
	srv.Env = maskKVs(strMap(e["env"]))
	srv.Headers = maskKVs(strMap(e["headers"]))
	srv.URL = maskURL(srv.URL)
	return srv
}

func (s *Service) claudeMCPFile(ctx context.Context, scope, project string) (string, error) {
	switch scope {
	case "user":
		return s.claudeJSON(s.Active(ctx, "claude")), nil
	case "project":
		p, err := s.project(ctx, project)
		if err != nil {
			return "", err
		}
		return inProject(p, ".mcp.json")
	}
	return "", errInvalid("unknown scope")
}

// MCP lists the servers: Claude's user ones (.claude.json) and the project's
// (.mcp.json) when one is given; Codex's [mcp_servers] of config.toml.
func (s *Service) MCP(ctx context.Context, provider, project string) (MCPList, error) {
	if !validProvider(provider) {
		return MCPList{}, errNotFound("agent")
	}
	out := MCPList{Account: s.Active(ctx, provider).Name, Servers: []MCPServer{}, Files: map[string]string{}}
	if provider == "codex" {
		path := s.codexConfigPath(ctx)
		out.Files["user"] = path
		data, err := readFile(path)
		if err != nil {
			return out, err
		}
		doc, err := parseTOML(string(data))
		if err != nil {
			return out, errf(409, "CONFIG_INVALID", "config.toml is not valid TOML: %v", err)
		}
		servers := strMap(doc.tree()["mcp_servers"])
		names := make([]string, 0, len(servers))
		for n := range servers {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			e := strMap(servers[n])
			if e == nil {
				continue
			}
			srv := MCPServer{Name: n, Scope: "user", Transport: "stdio", Enabled: true}
			if v, ok := e["enabled"].(bool); ok {
				srv.Enabled = v
			}
			srv.CanToggle = doc.table([]string{"mcp_servers", n}) != nil
			srv.Command, _ = e["command"].(string)
			srv.Args = maskArgs(strList(e["args"]))
			srv.Env = maskKVs(strMap(e["env"]))
			if u, ok := e["url"].(string); ok && u != "" {
				srv.Transport, srv.URL = "http", maskURL(u)
			}
			srv.Headers = maskKVs(strMap(e["http_headers"]))
			srv.BearerTokenEnv, _ = e["bearer_token_env_var"].(string)
			out.Servers = append(out.Servers, srv)
		}
		return out, nil
	}
	scopes := []string{"user"}
	if project != "" {
		scopes = append(scopes, "project")
	}
	for _, sc := range scopes {
		path, err := s.claudeMCPFile(ctx, sc, project)
		if err != nil {
			return out, err
		}
		out.Files[sc] = path
		o, err := readObjectFile(path)
		if err != nil {
			return out, err
		}
		m := o.child("mcpServers")
		for _, n := range m.keys {
			out.Servers = append(out.Servers, fromClaude(n, sc, m.get(n)))
		}
	}
	return out, nil
}

func cleanLine(s string, max int) bool {
	return len(s) <= max && !strings.ContainsAny(s, "\x00\r\n")
}

// validate checks a new server and returns it tidied.
func (in MCPInput) validate() (MCPInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !mcpName.MatchString(in.Name) {
		return in, errf(400, "MCP_NAME_INVALID", "use letters, digits, - and _ (at most 64)")
	}
	switch in.Transport {
	case "stdio":
		in.Command = strings.TrimSpace(in.Command)
		if in.Command == "" || !cleanLine(in.Command, 1024) {
			return in, errf(400, "MCP_COMMAND_INVALID", "a command is needed")
		}
		if len(in.Args) > 64 {
			return in, errInvalid("too many arguments")
		}
		for _, a := range in.Args {
			if !cleanLine(a, 4096) {
				return in, errInvalid("invalid argument")
			}
		}
		if len(in.Env) > 64 {
			return in, errInvalid("too many variables")
		}
		for k, v := range in.Env {
			if !envName.MatchString(k) || !cleanLine(v, 8192) {
				return in, errf(400, "MCP_ENV_INVALID", "invalid variable %.40s", k)
			}
		}
		in.URL, in.Headers = "", nil
	case "http", "sse":
		u, err := url.Parse(strings.TrimSpace(in.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(in.URL) > 2048 {
			return in, errf(400, "MCP_URL_INVALID", "an http or https address is needed")
		}
		in.URL = u.String()
		if len(in.Headers) > 64 {
			return in, errInvalid("too many headers")
		}
		for k, v := range in.Headers {
			if !headerName.MatchString(k) || !cleanLine(v, 8192) {
				return in, errf(400, "MCP_HEADER_INVALID", "invalid header %.40s", k)
			}
		}
		in.Command, in.Args, in.Env = "", nil, nil
	default:
		return in, errf(400, "MCP_TRANSPORT_INVALID", "transport must be stdio, http or sse")
	}
	return in, nil
}

// AddMCP adds a server; 409 MCP_EXISTS when the name is taken in that file.
func (s *Service) AddMCP(ctx context.Context, provider string, in MCPInput) error {
	if !validProvider(provider) {
		return errNotFound("agent")
	}
	in, err := in.validate()
	if err != nil {
		return err
	}
	if provider == "codex" {
		if in.Transport == "sse" {
			return errf(400, "MCP_TRANSPORT_INVALID", "Codex speaks stdio or http")
		}
		return updateTOMLFile(s.codexConfigPath(ctx), func(d *tomlDoc) error {
			if strMap(d.tree()["mcp_servers"])[in.Name] != nil {
				return errf(409, "MCP_EXISTS", "a server with this name exists already")
			}
			var lines []string
			if in.Transport == "stdio" {
				lines = append(lines, "command = "+tomlString(in.Command))
				if len(in.Args) > 0 {
					lines = append(lines, "args = "+tomlStrings(in.Args))
				}
				if len(in.Env) > 0 {
					lines = append(lines, "env = "+tomlInline(in.Env))
				}
			} else {
				lines = append(lines, "url = "+tomlString(in.URL))
				if len(in.Headers) > 0 {
					lines = append(lines, "http_headers = "+tomlInline(in.Headers))
				}
			}
			d.appendTable([]string{"mcp_servers", in.Name}, lines)
			return nil
		})
	}
	path, err := s.claudeMCPFile(ctx, in.Scope, in.Project)
	if err != nil {
		return err
	}
	return updateObjectFile(path, func(o *object) error {
		m := o.child("mcpServers")
		if m.has(in.Name) {
			return errf(409, "MCP_EXISTS", "a server with this name exists already")
		}
		entry := map[string]any{"type": in.Transport}
		if in.Transport == "stdio" {
			entry["command"] = in.Command
			entry["args"] = append([]string{}, in.Args...)
			env := in.Env
			if env == nil {
				env = map[string]string{}
			}
			entry["env"] = env
		} else {
			entry["url"] = in.URL
			if len(in.Headers) > 0 {
				entry["headers"] = in.Headers
			}
		}
		if err := m.setValue(in.Name, entry); err != nil {
			return err
		}
		o.setChild("mcpServers", m)
		return nil
	})
}

// RemoveMCP removes a server from its file.
func (s *Service) RemoveMCP(ctx context.Context, provider, scope, project, name string) error {
	if !validProvider(provider) {
		return errNotFound("agent")
	}
	if !mcpName.MatchString(name) {
		return errNotFound("server")
	}
	if provider == "codex" {
		return updateTOMLFile(s.codexConfigPath(ctx), func(d *tomlDoc) error {
			if d.removeTables([]string{"mcp_servers", name}) || d.removeKey([]string{"mcp_servers"}, name) {
				return nil
			}
			return errNotFound("server")
		})
	}
	path, err := s.claudeMCPFile(ctx, scope, project)
	if err != nil {
		return err
	}
	return updateObjectFile(path, func(o *object) error {
		m := o.child("mcpServers")
		if !m.has(name) {
			return errNotFound("server")
		}
		m.del(name)
		o.setChild("mcpServers", m)
		return nil
	})
}

// SetMCPEnabled turns a Codex server on or off ("enabled" in its table).
// Claude's files have no such switch.
func (s *Service) SetMCPEnabled(ctx context.Context, provider, name string, on bool) error {
	if provider != "codex" {
		return errf(400, "MCP_NO_TOGGLE", "Claude's MCP files have no on/off switch: remove the server instead")
	}
	if !mcpName.MatchString(name) {
		return errNotFound("server")
	}
	return updateTOMLFile(s.codexConfigPath(ctx), func(d *tomlDoc) error {
		path := []string{"mcp_servers", name}
		if d.table(path) == nil {
			return errNotFound("server")
		}
		if on {
			d.removeKey(path, "enabled")
			return nil
		}
		return d.setKey(path, "enabled", "false")
	})
}
