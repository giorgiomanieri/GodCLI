package agentcfg

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MCPLaunch is an MCP server as another program must start or reach it: unmasked, for
// GodCLI's own launches only (never sent to the interface).
type MCPLaunch struct {
	Name      string            `json:"name"`
	Transport string            `json:"transport"` // stdio | http
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
}

func strDict(v any) map[string]string {
	out := map[string]string{}
	for k, x := range strMap(v) {
		if s, ok := x.(string); ok {
			out[k] = s
		}
	}
	return out
}

// MCPServersFor returns the named servers of an agent's configuration, as that agent has
// them in project: for Claude its user servers, the project's local ones (.claude.json) and
// .mcp.json; for Codex config.toml. Names it does not have come back in missing, with why.
func (s *Service) MCPServersFor(ctx context.Context, provider, project string, names []string) (found []MCPLaunch, missing []string) {
	all := map[string]MCPLaunch{}
	add := func(name string, e map[string]any, codex bool) {
		if e == nil {
			return
		}
		l := MCPLaunch{Name: name, Transport: "stdio"}
		l.Command, _ = e["command"].(string)
		l.Args = strList(e["args"])
		l.Env = strDict(e["env"])
		typ, _ := e["type"].(string)
		u, _ := e["url"].(string)
		if u != "" || typ == "http" || typ == "streamable-http" || typ == "sse" {
			l.Transport, l.URL = "http", u
			if typ == "sse" {
				l.Transport = "sse"
			}
			if codex {
				l.Headers = strDict(e["http_headers"])
				if v, _ := e["bearer_token_env_var"].(string); v != "" && os.Getenv(v) != "" {
					l.Headers["Authorization"] = "Bearer " + os.Getenv(v)
				}
			} else {
				l.Headers = strDict(e["headers"])
			}
		}
		if on, ok := e["enabled"].(bool); ok && !on {
			return
		}
		all[name] = l
	}
	if provider == "codex" {
		if data, err := readFile(s.codexConfigPath(ctx)); err == nil {
			if doc, err := parseTOML(string(data)); err == nil {
				for n, v := range strMap(doc.tree()["mcp_servers"]) {
					add(n, strMap(v), true)
				}
			}
		}
	} else {
		readJSON := func(path string) map[string]any {
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			return m
		}
		cj := readJSON(s.claudeJSON(s.Active(ctx, "claude")))
		for n, v := range strMap(cj["mcpServers"]) {
			add(n, strMap(v), false)
		}
		if p, err := s.project(ctx, project); err == nil {
			for k, v := range strMap(cj["projects"]) {
				if strings.EqualFold(filepath.Clean(filepath.FromSlash(k)), filepath.Clean(p)) {
					for n, sv := range strMap(strMap(v)["mcpServers"]) {
						add(n, strMap(sv), false)
					}
				}
			}
			for n, v := range strMap(readJSON(filepath.Join(p, ".mcp.json"))["mcpServers"]) {
				add(n, strMap(v), false)
			}
		}
	}
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		l, ok := all[n]
		switch {
		case !ok:
			missing = append(missing, n+" (not configured)")
		case l.Transport == "sse":
			missing = append(missing, n+" (SSE servers are not supported)")
		case l.Transport == "stdio" && l.Command == "", l.Transport == "http" && l.URL == "":
			missing = append(missing, n+" (incomplete configuration)")
		default:
			found = append(found, l)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Name < found[j].Name })
	return found, missing
}
