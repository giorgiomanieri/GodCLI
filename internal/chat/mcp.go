package chat

// MCPLaunch is how each Claude and Codex start gets GodCLI's sessions MCP server.
type MCPLaunch struct {
	// ClaudeConfig is a file passed to claude --mcp-config ("" = none).
	ClaudeConfig string
	// CodexConfig are "key=value" overrides passed to codex as -c.
	CodexConfig []string
}

// SetMCP installs the sessions MCP server for the next starts.
func (s *Service) SetMCP(m MCPLaunch) {
	s.mu.Lock()
	s.mcp = m
	s.mu.Unlock()
}

func (s *Service) mcpLaunch() MCPLaunch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mcp
}
