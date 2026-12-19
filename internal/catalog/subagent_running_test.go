package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunningFromRows(t *testing.T) {
	cases := []struct {
		name string
		rows []string
		want bool
	}{
		{"no turn yet", nil, true},
		{"answer ended", []string{
			`{"type":"user","message":{"content":"go"}}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn"}}`,
		}, false},
		{"tool call waiting", []string{
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}],"stop_reason":"tool_use"}}`,
		}, true},
		{"tool result back, next answer not yet", []string{
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}],"stop_reason":"tool_use"}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`,
		}, true},
		{"handback", []string{
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"SubagentHandback"}],"stop_reason":"tool_use"}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`,
		}, false},
		{"interrupted", []string{
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}`,
			`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
		}, false},
		{"streaming answer", []string{
			`{"type":"assistant","message":{"content":[{"type":"text","text":"wor"}],"stop_reason":null}}`,
		}, true},
		{"other rows ignored", []string{
			`{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}}`,
			`{"type":"summary","summary":"x"}`,
			`not json`,
		}, false},
	}
	for _, c := range cases {
		if got := runningFromRows([]byte(strings.Join(c.rows, "\n"))); got != c.want {
			t.Errorf("%s: running = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAgentRunningReadsTheEndOfALongFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-a.jsonl")
	pad := `{"type":"user","message":{"content":"` + strings.Repeat("x", 1000) + `"}}` + "\n"
	body := strings.Repeat(pad, 400) + `{"type":"assistant","message":{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn"}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if agentRunning(path) {
		t.Fatal("a finished agent reads as running")
	}
	if agentRunning(filepath.Join(t.TempDir(), "missing.jsonl")) {
		t.Fatal("a missing file reads as running")
	}
}
