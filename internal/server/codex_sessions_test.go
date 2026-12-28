package server

import (
	"strings"
	"testing"
)

// Claude and Codex reach each other the same way: both are told how to write and to answer.
func TestBothAgentsAreToldHowToReachEachOther(t *testing.T) {
	for name, text := range map[string]string{"claude": OpenSessionsPrompt, "codex": withCodexSessions("# Rules")} {
		for _, want := range []string{"open_session", "in its running turn", "afterTurn", "[Message from another GodCLI session"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: no %q", name, want)
			}
		}
	}
	if got := withCodexSessions(""); got != CodexSessionsPrompt {
		t.Errorf("without rules: %q", got)
	}
}
