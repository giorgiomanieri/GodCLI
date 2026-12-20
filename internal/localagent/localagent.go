// Package localagent holds what the MCP tool local_agent shares with the chat: the events of
// a run of GodCLI's agent loop (package ollama) and the record of each task (runs.go).
package localagent

import "encoding/json"

// Event is one step of a run: thinking, text, tool_call, tool_result or final.
type Event struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId,omitempty"`
	Text      string          `json:"text,omitempty"`
	CallID    string          `json:"callId,omitempty"`
	Tool      string          `json:"tool,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Status    string          `json:"status,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Message   string          `json:"message,omitempty"`
}

// ResultText is a tool result as text.
func ResultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}
