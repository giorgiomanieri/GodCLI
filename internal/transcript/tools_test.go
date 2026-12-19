package transcript

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	codexToolsFixture   = "testdata/codex/rollout-2026-12-19T12-00-00-019b2a10-bbbb-7bbb-8ccc-0123456789ab.jsonl"
	claudeExtrasFixture = "testdata/claude/77777777-7777-7777-7777-777777777777.jsonl"
)

// inputOf decodes a Codex tool input (a JSON-encoded string holding an object).
func inputOf(t *testing.T, m Message) map[string]any {
	t.Helper()
	var s string
	if err := json.Unmarshal(m.ToolInput, &s); err != nil {
		t.Fatalf("input of %s is not a string: %s", m.ToolName, m.ToolInput)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("input of %s: %v", m.ToolName, err)
	}
	return v
}

func TestCodexToolKinds(t *testing.T) {
	ix := mustIndex(t, codexToolsFixture)
	p := mustPage(t, ix, -1, 0)
	var got []string
	for _, m := range p.Messages {
		got = append(got, string(m.Kind)+"/"+m.ToolName+"/"+m.ToolID)
	}
	want := []string{
		"text//",
		"tool_use/Edit/call_p#0", "tool_use/Write/call_p#1",
		"tool_use/Bash/call_l",
		"tool_use/Bash/call_e", "tool_use/WebSearch/call_e~1", "tool_use/TodoWrite/call_e~2",
		"tool_use/exec/call_x",
		"tool_use/WebSearch/ws_9",
		"tool_use/mcp__docs__search/call_m",
		"tool_use/Edit/call_d#0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("messages = %q\nwant       %q", got, want)
	}
	if ix.Total() != len(want) {
		t.Errorf("total = %d", ix.Total())
	}
	m := p.Messages
	if im := m[0].Images; len(im) != 1 || im[0].MediaType != "image/png" || im[0].Data != "AAAA" {
		t.Errorf("user image = %+v", im)
	}
	t.Run("patch cards", func(t *testing.T) {
		in := inputOf(t, m[1])
		if in["file_path"] != "a.go" || in["old_string"] != "func a() {\n\treturn 1\n}" || in["new_string"] != "func a() {\n\treturn 2\n}" {
			t.Errorf("edit input = %v", in)
		}
		if in := inputOf(t, m[2]); in["file_path"] != "b.txt" || in["new_string"] != "hello" || in["old_string"] != "" {
			t.Errorf("write input = %v", in)
		}
		for _, i := range []int{1, 2} {
			if r := m[i].ToolResult; r == nil || !r.IsError || r.Content != "conflict in a.go" {
				t.Errorf("patch result %d = %+v", i, r)
			}
		}
		if in := inputOf(t, m[10]); in["deleted"] != true || in["file_path"] != "c.txt" {
			t.Errorf("delete input = %v", in)
		}
		if r := m[10].ToolResult; r == nil || r.IsError {
			t.Errorf("patch without a report = %+v", r)
		}
	})
	t.Run("shell", func(t *testing.T) {
		if in := inputOf(t, m[3]); in["command"] != "ls -la" {
			t.Errorf("local shell = %v", in)
		}
		if r := m[3].ToolResult; r == nil || r.Content != "file.txt" || r.IsError {
			t.Errorf("local shell result = %+v", r)
		}
		if in := inputOf(t, m[4]); in["command"] != "git status" || in["description"] != "check" {
			t.Errorf("exec shell = %v", in)
		}
		if r := m[4].ToolResult; r == nil || r.Content != "fatal" || !r.IsError {
			t.Errorf("exec shell result = %+v", r)
		}
		if m[5].ToolResult == nil || m[6].ToolResult == nil {
			t.Error("suffixed exec rows must be closed")
		}
		if in := inputOf(t, m[5]); in["query"] != "go regexp" {
			t.Errorf("exec search = %v", in)
		}
		if m[7].ToolResult != nil {
			t.Errorf("unrecognized exec has no output row: %+v", m[7].ToolResult)
		}
	})
	t.Run("search, mcp and usage", func(t *testing.T) {
		if in := inputOf(t, m[8]); in["query"] != "gust factor | wind speed" {
			t.Errorf("web search = %v", in)
		}
		if r := m[8].ToolResult; r == nil || !strings.Contains(r.Content, "https://example.org/g") {
			t.Errorf("web search result = %+v", r)
		}
		if r := m[9].ToolResult; r == nil || r.Content != "found" || string(m[9].ToolInput) != `"{\"q\":\"x\"}"` {
			t.Errorf("mcp call = %s %+v", m[9].ToolInput, r)
		}
		if p.TokenUsage == nil || p.TokenUsage.Used != 1234 || p.TokenUsage.Total != 258400 {
			t.Errorf("token usage = %+v", p.TokenUsage)
		}
	})
	// Pages cut through the rows of one line keep pairing their results.
	if pg := mustPage(t, ix, 2, 5); len(pg.Messages) != 2 || pg.Messages[1].ToolID != "call_e~1" || pg.Messages[0].ToolResult == nil {
		t.Errorf("page = %+v", pg.Messages)
	}
}

func TestParseExecScript(t *testing.T) {
	src := "const cmds = [\"ls\", 'pwd'];\nawait Promise.all(cmds.map(command => tools.shell_command({ command })));\n" +
		"const patch = \"*** Begin Patch\\n*** Add File: x.txt\\n+hi\\n*** End Patch\";\ntools.apply_patch(patch);"
	ops := parseCodexExecScript(src)
	var kinds []string
	for _, op := range ops {
		kinds = append(kinds, op.kind+":"+op.command)
	}
	if !reflect.DeepEqual(kinds, []string{"shell:ls", "shell:pwd", "patch:"}) {
		t.Fatalf("ops = %q", kinds)
	}
	if ch := parseCodexPatch(ops[2].patch); len(ch) != 1 || ch[0].path != "x.txt" || ch[0].newText != "hi" {
		t.Errorf("patch = %+v", ch)
	}
	if got := decodeJSLiteral("`a\\nb \\` c`"); got != "a\nb ` c" {
		t.Errorf("template literal = %q", got)
	}
}

func TestClaudeImagesAttachmentsAndAgents(t *testing.T) {
	old := maxImageBytes
	maxImageBytes = 40
	defer func() { maxImageBytes = old }()
	ix := mustIndex(t, claudeExtrasFixture)
	p := mustPage(t, ix, -1, 0)
	if len(p.Messages) != 3 || ix.Total() != 3 {
		t.Fatalf("messages = %d total %d, want 3", len(p.Messages), ix.Total())
	}
	im := p.Messages[0].Images
	if len(im) != 2 || im[0].Data != "QUJD" || im[0].MediaType != "image/jpeg" {
		t.Fatalf("images = %+v", im)
	}
	if !im[1].Omitted || im[1].Data != "" || im[1].Bytes != 48 || im[1].MediaType != "image/png" {
		t.Errorf("oversized image = %+v", im[1])
	}
	att := p.Messages[1]
	if att.Role != "user" || len(att.Images) != 1 || att.Images[0].Data != "Q0FU" || len(att.Files) != 1 || att.Files[0].Name != "cat.png" {
		t.Errorf("attached image = %+v", att)
	}
	agent := p.Messages[2]
	if agent.ToolName != "Agent" || agent.AgentID != "abc123" || agent.ToolResult == nil || agent.ToolResult.Content != "done" {
		t.Errorf("agent call = %+v", agent)
	}
}
