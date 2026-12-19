package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const parentSID = "88888888-8888-8888-8888-888888888888"

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// subagentSetup writes a Claude session that spawned two agents: one with a meta file, one
// (older layout) known only from the tool result in the parent transcript.
func subagentSetup(t *testing.T) (*Catalog, Roots) {
	t.Helper()
	c, roots := setup(t)
	proj := filepath.Join(roots.ClaudeProjects, "C--work-agents")
	row := func(s string) string {
		return strings.ReplaceAll(s, "SID", parentSID)
	}
	writeLines(t, filepath.Join(proj, parentSID+".jsonl"),
		row(`{"type":"user","uuid":"u1","parentUuid":null,"sessionId":"SID","cwd":"D:\\agents","timestamp":"2026-12-19T09:00:00.000Z","message":{"role":"user","content":"Spawn two agents"}}`),
		row(`{"type":"assistant","uuid":"a1","parentUuid":"u1","sessionId":"SID","timestamp":"2026-12-19T09:00:01.000Z","message":{"id":"m1","role":"assistant","model":"claude-opus-5","content":[{"type":"tool_use","id":"toolu_one","name":"Agent","input":{"description":"First"}},{"type":"tool_use","id":"toolu_two","name":"Task","input":{"description":"Second"}}]}}`),
		row(`{"type":"user","uuid":"r2","parentUuid":"a1","sessionId":"SID","timestamp":"2026-12-19T09:00:02.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_two","content":"ok"}]},"toolUseResult":{"agentId":"two","description":"Second job"}}`),
	)
	sub := filepath.Join(proj, parentSID, "subagents")
	writeLines(t, filepath.Join(sub, "agent-one.jsonl"),
		row(`{"type":"user","uuid":"s1","parentUuid":null,"isSidechain":true,"agentId":"one","sessionId":"SID","timestamp":"2026-12-19T09:00:03.000Z","message":{"role":"user","content":"Do the first job"}}`),
		row(`{"type":"assistant","uuid":"s2","parentUuid":"s1","isSidechain":true,"agentId":"one","sessionId":"SID","timestamp":"2026-12-19T09:00:04.000Z","message":{"id":"m2","role":"assistant","model":"claude-haiku-5","content":[{"type":"text","text":"Working"}]}}`),
		row(`{"type":"assistant","uuid":"s3","parentUuid":"s2","isSidechain":true,"agentId":"one","sessionId":"SID","timestamp":"2026-12-19T09:00:09.000Z","message":{"id":"m3","role":"assistant","model":"claude-haiku-5","content":[{"type":"text","text":"Done"}]}}`),
	)
	writeLines(t, filepath.Join(sub, "agent-one.meta.json"), `{"agentType":"general-purpose","description":"First job","toolUseId":"toolu_one"}`)
	writeLines(t, filepath.Join(sub, "agent-two.jsonl"),
		row(`{"type":"user","uuid":"t1","parentUuid":null,"isSidechain":true,"agentId":"two","sessionId":"SID","timestamp":"2026-12-19T09:00:05.000Z","message":{"role":"user","content":"Do the second job"}}`),
	)
	writeLines(t, filepath.Join(sub, "notes.txt"), "not an agent")
	if _, err := c.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, roots
}

func TestSubagents(t *testing.T) {
	ctx := context.Background()
	c, _ := subagentSetup(t)

	sessions, err := c.Sessions(ctx, `D:\agents`, 0)
	if err != nil || len(sessions) != 1 || sessions[0].ID != parentSID {
		t.Fatalf("agent transcripts must not be sessions: %+v %v", sessions, err)
	}
	list, err := c.Subagents(ctx, parentSID)
	if err != nil || len(list) != 2 {
		t.Fatalf("subagents = %+v %v", list, err)
	}
	one, two := list[0], list[1]
	if one.AgentID != "one" || one.Description != "First job" || one.ToolUseID != "toolu_one" || one.Total != 3 || one.LastTimestamp != "2026-12-19T09:00:09.000Z" {
		t.Errorf("first agent = %+v", one)
	}
	if two.AgentID != "two" || two.Description != "Second job" || two.ToolUseID != "toolu_two" || two.Total != 1 {
		t.Errorf("second agent (from the parent transcript) = %+v", two)
	}

	page, err := c.SubagentMessages(ctx, parentSID, "one", 2, 0)
	if err != nil || page.Total != 3 || len(page.Messages) != 2 || !page.HasMore || page.Messages[1].Content != "Done" {
		t.Fatalf("agent page = %+v %v", page, err)
	}
	if page, _ := c.SubagentMessages(ctx, parentSID, "one", 2, 2); len(page.Messages) != 1 || page.Messages[0].Content != "Do the first job" {
		t.Errorf("older agent page = %+v", page.Messages)
	}

	for _, bad := range []string{"../x", "a/b", "", strings.Repeat("a", 81), "..", "one.jsonl"} {
		if _, err := c.SubagentMessages(ctx, parentSID, bad, 10, 0); !errors.Is(err, ErrBadAgentID) {
			t.Errorf("agent id %q: %v", bad, err)
		}
	}
	if _, err := c.SubagentMessages(ctx, parentSID, "missing", 10, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing agent: %v", err)
	}
	if _, err := c.Subagents(ctx, "no-such-session"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing session: %v", err)
	}

	msgs, err := c.Messages(ctx, "claude", parentSID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, m := range msgs.Messages {
		if m.ToolID != "" {
			ids[m.ToolID] = m.AgentID
		}
	}
	if ids["toolu_one"] != "one" || ids["toolu_two"] != "two" {
		t.Errorf("agent ids on the calls = %v", ids)
	}
}

func TestCodexThreadNames(t *testing.T) {
	ctx := context.Background()
	c, roots := setup(t)
	writeLines(t, filepath.Join(filepath.Dir(roots.CodexSessions), "session_index.jsonl"),
		`{"id":"019b2a10-aaaa-7bbb-8ccc-0123456789ab","thread_name":"Old name","updated_at":"x"}`,
		`{"id":"019b2a10-aaaa-7bbb-8ccc-0123456789ab","thread_name":"Renamed  thread","updated_at":"y"}`,
		`not json`,
	)
	c.Scan(ctx)
	sessions, err := c.Sessions(ctx, `D:\proj`, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range sessions {
		if s.Provider == "codex" {
			found = true
			if s.Title != "Renamed thread" {
				t.Errorf("codex title = %q", s.Title)
			}
		}
	}
	if !found {
		t.Fatalf("no codex session in %+v", sessions)
	}
}
