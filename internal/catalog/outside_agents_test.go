package catalog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexLaunches(t *testing.T) {
	const id = "01a29c4a-e3b5-72e0-a7e2-91896dec1454"
	for _, tc := range []struct {
		command     string
		dir, resume string
		description string
	}{
		{`codex exec -m gpt-6.3-astra --sandbox danger-full-access -C D:/copy --output-last-message "C:/x/a.md" - < "C:/x/brief_one.md" > "C:/x/a.out" 2>&1; echo esito $?`, "d:/copy", "", "gpt-6.3-astra · brief_one"},
		{`cd /d/main && codex exec -C D:/copy resume ` + id + ` - < fix.md`, "d:/copy", id, "Codex · fix"},
		{`"/c/Users/me/npm/codex.cmd" -m gpt-6.3-astra exec "do it"`, "d:/main", "", "gpt-6.3-astra"},
		{`codex exec -C /d/Copy "do it"`, "d:/copy", "", "Codex"},
	} {
		got := codexLaunches(tc.command, "", `D:\main`)
		if len(got) != 1 || sameDirKey(got[0].dir) != tc.dir || got[0].resume != tc.resume || got[0].description != tc.description {
			t.Errorf("%s\n= %+v", tc.command, got)
		}
	}
	for _, no := range []string{`grep -rn "codex exec" .`, `codex login`, `echo codex exec`, `ps | grep codex`} {
		if got := codexLaunches(no, "", "D:/main"); len(got) != 0 {
			t.Errorf("%s = %+v", no, got)
		}
	}
}

func TestSubagentsListsCodexStartedFromTheShell(t *testing.T) {
	ctx := context.Background()
	c, roots := setup(t)
	const parent = "99999999-9999-4999-8999-999999999999"
	const older, fresh, byHand = "01a29c4a-0000-7000-8000-000000000001", "01a29c4a-0000-7000-8000-000000000002", "01a29c4a-0000-7000-8000-000000000003"
	codex := func(id, origin, start string, more ...string) string {
		p := filepath.Join(roots.CodexSessions, "2026", "12", "22", "rollout-2026-12-22T09-00-00-"+id+".jsonl")
		writeLines(t, p, append([]string{
			`{"timestamp":"` + start + `","type":"session_meta","payload":{"id":"` + id + `","timestamp":"` + start + `","cwd":"D:\\copy","originator":"` + origin + `"}}`,
			`{"timestamp":"` + start + `","type":"event_msg","payload":{"type":"task_started","turn_id":"t"}}`,
			`{"timestamp":"` + start + `","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"work"}]}}`}, more...)...)
		return p
	}
	codex(older, "codex_exec", "2026-12-21T08:00:00.000Z", `{"timestamp":"2026-12-21T09:00:00.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t"}}`)
	freshPath := codex(fresh, "codex_exec", "2026-12-22T09:00:58.000Z")
	codex(byHand, "codex_cli_rs", "2026-12-22T09:01:00.000Z")
	call := func(id, at, command string) string {
		return `{"type":"assistant","uuid":"` + id + `","parentUuid":null,"sessionId":"` + parent + `","cwd":"D:\\main","timestamp":"` + at + `","message":{"id":"m` + id + `","role":"assistant","model":"claude-opus-5-6","content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":"` + command + `","timeout":5000}}]}}`
	}
	writeLines(t, filepath.Join(roots.ClaudeProjects, "D--main", parent+".jsonl"),
		`{"type":"user","uuid":"u","parentUuid":null,"sessionId":"`+parent+`","cwd":"D:\\main","timestamp":"2026-12-22T08:59:00.000Z","message":{"role":"user","content":"go"}}`,
		call("call_resume", "2026-12-22T09:00:00.000Z", "codex exec -C D:/copy resume "+older+" - < a.md"),
		call("call_fresh", "2026-12-22T09:01:03.000Z", "codex exec -m gpt-6.3-astra -C D:/copy - < brief_b.md"),
	)
	if _, err := c.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := c.Subagents(ctx, parent)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	a, b := list[0], list[1]
	if a.SessionID != fresh || a.Provider != "codex" || !a.Running || a.ToolUseID != "call_fresh" || a.Description != "gpt-6.3-astra · brief_b" {
		t.Errorf("fresh = %+v", a)
	}
	if b.SessionID != older || b.Running || !strings.HasPrefix(b.LastTimestamp, "2026-12-21T09") {
		t.Errorf("resumed = %+v", b)
	}
	// It ends: the next listing says so.
	f, err := os.OpenFile(freshPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"timestamp":"2026-12-22T09:30:00.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t"}}` + "\n")
	f.Close()
	if list, _ = c.Subagents(ctx, parent); len(list) != 2 || list[0].Running {
		t.Errorf("after the end = %+v", list)
	}
}
