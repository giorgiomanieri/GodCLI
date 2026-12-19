package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	claudeFixture = "testdata/claude/11111111-1111-1111-1111-111111111111.jsonl"
	codexFixture  = "testdata/codex/rollout-2026-12-19T11-00-00-019b2a10-aaaa-7bbb-8ccc-0123456789ab.jsonl"
)

func mustIndex(t *testing.T, path string) *Index {
	t.Helper()
	ix, err := BuildIndex(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func mustPage(t *testing.T, ix *Index, limit, offset int) Page {
	t.Helper()
	p, err := ix.ReadPage(limit, offset)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestClaudeConversation(t *testing.T) {
	ix := mustIndex(t, claudeFixture)
	if ix.Provider() != ProviderClaude {
		t.Fatalf("provider = %s", ix.Provider())
	}
	if got := ix.Total(); got != 7 {
		t.Fatalf("Total = %d, want 7", got)
	}
	p := mustPage(t, ix, -1, 0)
	if len(p.Messages) != 7 {
		t.Fatalf("all messages = %d, want 7", len(p.Messages))
	}
	type want struct {
		kind    Kind
		role    string
		content string
	}
	wants := []want{
		{KindText, "user", "Read the file notes.txt please"},
		{KindThinking, "", "I should read it"},
		{KindText, "assistant", "Let me read it."},
		{KindToolUse, "", ""},
		{KindText, "assistant", "The file has two lines."},
		{KindText, "user", "Edited question with a picture"},
		{KindText, "assistant", "Final answer on the live branch."},
	}
	for i, w := range wants {
		m := p.Messages[i]
		if m.Kind != w.kind || m.Role != w.role || m.Content != w.content {
			t.Errorf("message %d = {%s %s %q}, want {%s %s %q}", i, m.Kind, m.Role, m.Content, w.kind, w.role, w.content)
		}
	}
	for _, m := range p.Messages {
		if strings.Contains(m.Content, "abandoned") || strings.Contains(m.Content, "First attempt") {
			t.Errorf("superseded branch leaked: %q", m.Content)
		}
	}

	t.Run("tool call is paired with its result", func(t *testing.T) {
		m := p.Messages[3]
		if m.ToolName != "Read" || m.ToolID != "toolu_1" {
			t.Fatalf("tool = %s/%s", m.ToolName, m.ToolID)
		}
		if m.ToolResult == nil || m.ToolResult.Content != "line one\nline two" || m.ToolResult.IsError {
			t.Fatalf("result = %+v", m.ToolResult)
		}
		if !strings.Contains(string(m.ToolResult.ToolUseResult), "numLines") || m.ToolResult.Timestamp == "" {
			t.Errorf("toolUseResult/timestamp missing: %+v", m.ToolResult)
		}
		if !strings.Contains(string(m.ToolInput), "notes.txt") {
			t.Errorf("input = %s", m.ToolInput)
		}
	})
	t.Run("usage sits on one message per response", func(t *testing.T) {
		var carriers []int
		for i, m := range p.Messages {
			if m.ResponseUsage != nil {
				carriers = append(carriers, i)
			}
		}
		if !reflect.DeepEqual(carriers, []int{2, 4}) {
			t.Fatalf("usage carriers = %v, want [2 4]", carriers)
		}
		if u := p.Messages[2].ResponseUsage; u.OutputTokens != 30 || u.CacheReadInputTokens != 100 || p.Messages[2].ResponseUsageID != "msg_1" {
			t.Errorf("usage = %+v id %s", u, p.Messages[2].ResponseUsageID)
		}
		if p.Messages[6].ResponseUsage != nil || p.Messages[6].Model != "" {
			t.Errorf("synthetic row must carry neither usage nor model: %+v", p.Messages[6])
		}
		if p.Messages[2].Model != "claude-opus-5" {
			t.Errorf("model = %q", p.Messages[2].Model)
		}
	})
	t.Run("image and anchor", func(t *testing.T) {
		m := p.Messages[5]
		if len(m.Images) != 1 || m.Images[0].Data != "iVBORw0KGgo=" || m.Images[0].MediaType != "image/png" {
			t.Errorf("images = %+v", m.Images)
		}
		if m.TranscriptAnchorID != "u5" {
			t.Errorf("anchor = %q", m.TranscriptAnchorID)
		}
		if p.Messages[2].TranscriptAnchorID != "" {
			t.Errorf("assistant rows have no anchor")
		}
	})
}

func TestPagination(t *testing.T) {
	ix := mustIndex(t, claudeFixture)
	tests := []struct {
		name          string
		limit, offset int
		first, last   string // content of the first/last message of the page ("" = skip check)
		n             int
		hasMore       bool
	}{
		{"newest two", 2, 0, "Edited question with a picture", "Final answer on the live branch.", 2, true},
		{"next two", 2, 2, "", "The file has two lines.", 2, true},
		{"oldest remainder", 5, 4, "Read the file notes.txt please", "", 3, false},
		{"offset at the end", 3, 7, "", "", 0, false},
		{"offset beyond total", 3, 99, "", "", 0, false},
		{"zero limit", 0, 0, "", "", 0, true},
		{"limit larger than total", 100, 0, "Read the file notes.txt please", "Final answer on the live branch.", 7, false},
		{"all older than offset", -1, 5, "Read the file notes.txt please", "", 2, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := mustPage(t, ix, tc.limit, tc.offset)
			if len(p.Messages) != tc.n || p.HasMore != tc.hasMore || p.Total != 7 {
				t.Fatalf("n=%d hasMore=%v total=%d, want n=%d hasMore=%v total=7", len(p.Messages), p.HasMore, p.Total, tc.n, tc.hasMore)
			}
			if tc.n > 0 {
				if tc.first != "" && p.Messages[0].Content != tc.first {
					t.Errorf("first = %q, want %q", p.Messages[0].Content, tc.first)
				}
				if tc.last != "" && p.Messages[len(p.Messages)-1].Content != tc.last {
					t.Errorf("last = %q, want %q", p.Messages[len(p.Messages)-1].Content, tc.last)
				}
			}
		})
	}
	// Any partition of the conversation into pages reassembles to the whole.
	var wantIDs []string
	for _, m := range mustPage(t, ix, -1, 0).Messages {
		wantIDs = append(wantIDs, m.ID)
	}
	for size := 1; size <= 8; size++ {
		var ids []string
		for off := 0; off < ix.Total(); off += size {
			p := mustPage(t, ix, size, off)
			var page []string
			for _, m := range p.Messages {
				page = append(page, m.ID)
			}
			ids = append(page, ids...)
		}
		if !reflect.DeepEqual(ids, wantIDs) {
			t.Errorf("page size %d: ids %v, want %v", size, ids, wantIDs)
		}
	}
}

func TestCodexConversation(t *testing.T) {
	ix := mustIndex(t, codexFixture)
	if ix.Provider() != ProviderCodex {
		t.Fatalf("provider = %s", ix.Provider())
	}
	if got := ix.Total(); got != 9 {
		t.Fatalf("Total = %d, want 9", got)
	}
	p := mustPage(t, ix, -1, 0)
	kinds := make([]string, len(p.Messages))
	for i, m := range p.Messages {
		kinds[i] = string(m.Kind) + "/" + m.ToolName
	}
	wantKinds := []string{"text/", "thinking/", "tool_use/Bash", "text/", "text/", "tool_use/TodoWrite", "tool_use/WebSearch", "tool_use/ApplyPatch", "task_notification/"}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Fatalf("kinds = %v\nwant   %v", kinds, wantKinds)
	}
	if m := p.Messages[0]; m.Content != "List the files here" || len(m.Images) != 1 || m.Images[0].Path != "D:/shots/a.png" {
		t.Errorf("user message = %+v", m)
	}
	bash := p.Messages[2]
	if bash.ToolResult == nil || bash.ToolResult.Content != "file not found" || !bash.ToolResult.IsError {
		t.Errorf("bash result = %+v", bash.ToolResult)
	}
	if string(bash.ToolInput) != `"{\"command\":\"dir\"}"` {
		t.Errorf("bash input = %s", bash.ToolInput)
	}
	if m := p.Messages[3]; m.Content != "The command failed." || len(m.MemoryCitations) != 1 || m.MemoryCitations[0].Note != "a note" {
		t.Errorf("assistant = %+v", m)
	}
	if got := p.Messages[5].ToolInput; !strings.Contains(string(got), "Fix") || p.Messages[5].ToolResult == nil {
		t.Errorf("plan = %s %+v", got, p.Messages[5].ToolResult)
	}
	if p.Messages[7].ToolResult == nil || p.Messages[7].ToolResult.Content != "{}" {
		t.Errorf("custom tool output = %+v", p.Messages[7].ToolResult)
	}
	if m := p.Messages[8]; m.Summary != "Turn interrupted" {
		t.Errorf("note = %+v", m)
	}
	if pg := mustPage(t, ix, 2, 1); len(pg.Messages) != 2 || pg.Messages[1].ToolName != "ApplyPatch" || !pg.HasMore {
		t.Errorf("page = %+v", pg)
	}
}

// The count the index derives by scanning must equal what the normalizer produces, line by line.
func TestIndexCountsMatchNormalizer(t *testing.T) {
	for _, path := range []string{claudeFixture, codexFixture, codexToolsFixture, claudeExtrasFixture} {
		ix := mustIndex(t, path)
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		for i := range ix.rows {
			r := ix.rows[i]
			line, err := ix.readLineAt(f, i)
			if err != nil {
				t.Fatal(err)
			}
			var msgs []Message
			if r.kind == rkOther {
				continue
			}
			if ix.provider == ProviderCodex {
				msgs, _ = normalizeCodexLine(line, "s", r.off)
			} else {
				msgs, _ = normalizeClaudeRow(line, "s", r.off)
			}
			if got := countVisible(msgs); got != int(r.msgs) {
				t.Errorf("%s line %d: index says %d messages, normalizer %d", filepath.Base(path), i, r.msgs, got)
			}
		}
		f.Close()
		if all := mustPage(t, ix, -1, 0); len(all.Messages) != ix.Total() {
			t.Errorf("%s: page has %d messages, index total %d", filepath.Base(path), len(all.Messages), ix.Total())
		}
	}
}

// Rows the scanner cannot classify alone go through the real normalizer: the totals still agree.
func TestAmbiguousRowsStayExact(t *testing.T) {
	dir := t.TempDir()
	sid := "22222222-2222-2222-2222-222222222222"
	lines := []string{
		`{"type":"user","uuid":"a","parentUuid":null,"sessionId":"` + sid + `","timestamp":"t1","message":{"role":"user","content":"<command-name>/model</command-name><command-message>model</command-message><command-args>opus</command-args>"}}`,
		`{"type":"user","uuid":"b","parentUuid":"a","sessionId":"` + sid + `","timestamp":"t2","message":{"role":"user","content":"<local-command-stdout>@001b[1mdone@001b[0m</local-command-stdout>"}}`,
		`{"type":"user","uuid":"c","parentUuid":"b","sessionId":"` + sid + `","timestamp":"t3","message":{"role":"user","content":"look <files_input>\n1. D:\\x\\a.txt (original name: a.txt)\n</files_input>"}}`,
		`{"type":"user","uuid":"d","parentUuid":"c","sessionId":"` + sid + `","timestamp":"t4","message":{"role":"user","content":"<pasted_content id=\"7\">\nbody\n</pasted_content id=\"7\"> tail"}}`,
		`{"type":"user","uuid":"e","parentUuid":"d","sessionId":"` + sid + `","timestamp":"t5","isCompactSummary":true,"message":{"role":"user","content":"This session is being continued from a previous conversation. Summary."}}`,
		`{"type":"system","subtype":"compact_boundary","uuid":"f","parentUuid":"e","sessionId":"` + sid + `","timestamp":"t6","compactMetadata":{"trigger":"auto","preTokens":725000,"postTokens":18000,"durationMs":142000}}`,
		`{"type":"attachment","uuid":"g","parentUuid":"f","sessionId":"` + sid + `","timestamp":"t7","attachment":{"type":"queued_command","prompt":"steered in","source_uuid":"q1"}}`,
		`{"type":"assistant","uuid":"h","parentUuid":"g","sessionId":"` + sid + `","timestamp":"t8","thinkingDisplay":"updates","message":{"id":"m","role":"assistant","model":"claude-opus-5","content":[{"type":"thinking","thinking":" progress line "}]}}`,
	}
	lines[1] = strings.ReplaceAll(lines[1], "@", string(rune(92))+"u")
	path := filepath.Join(dir, sid+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ix := mustIndex(t, path)
	p := mustPage(t, ix, -1, 0)
	if ix.Total() != len(p.Messages) || len(p.Messages) != 8 {
		t.Fatalf("total %d, page %d, want 8", ix.Total(), len(p.Messages))
	}
	got := []string{}
	for _, m := range p.Messages {
		got = append(got, m.Content)
	}
	want := []string{"/model opus", "done", "look", "body tail", "This session is being continued from a previous conversation. Summary.",
		"Compacted · auto · 725K → 18K tokens · 2m 22s", "steered in", "progress line"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("contents = %q\nwant      %q", got, want)
	}
	if f := p.Messages[2].Files; len(f) != 1 || f[0].Path != "D:/x/a.txt" || f[0].Name != "a.txt" {
		t.Errorf("files = %+v", f)
	}
	if m := p.Messages[6]; m.TranscriptAnchorID != "" || m.ID != "q1_text" && m.ID != "q1" {
		t.Errorf("queued command = %+v", m)
	}
}

func TestExtendAppendRewriteAndPartialLine(t *testing.T) {
	dir := t.TempDir()
	sid := "33333333-3333-3333-3333-333333333333"
	path := filepath.Join(dir, sid+".jsonl")
	row := func(uuid, parent, text string) string {
		return fmt.Sprintf(`{"type":"user","uuid":%q,"parentUuid":%q,"sessionId":%q,"timestamp":"t","message":{"role":"user","content":%q}}`, uuid, parent, sid, text) + "\n"
	}
	write := func(s string, flag int) {
		f, err := os.OpenFile(path, flag, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	write(row("a", "", "one")+row("b", "a", "two"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	ix := mustIndex(t, path)
	if ix.Total() != 2 {
		t.Fatalf("total = %d", ix.Total())
	}
	if rebuilt, err := ix.Extend(); err != nil || rebuilt {
		t.Fatalf("idle extend: rebuilt=%v err=%v", rebuilt, err)
	}

	// A half-written line is not consumed...
	third := row("c", "b", "three")
	write(third[:20], os.O_APPEND|os.O_WRONLY)
	if rebuilt, err := ix.Extend(); err != nil || rebuilt || ix.Total() != 2 {
		t.Fatalf("partial: rebuilt=%v err=%v total=%d", rebuilt, err, ix.Total())
	}
	// ...until it is finished.
	write(third[20:], os.O_APPEND|os.O_WRONLY)
	if rebuilt, err := ix.Extend(); err != nil || rebuilt || ix.Total() != 3 || ix.Lines() != 3 {
		t.Fatalf("append: rebuilt=%v err=%v total=%d lines=%d", rebuilt, err, ix.Total(), ix.Lines())
	}
	if p := mustPage(t, ix, 1, 0); p.Messages[0].Content != "three" {
		t.Errorf("newest = %q", p.Messages[0].Content)
	}

	// Rewritten with the same size: the fingerprint catches it.
	orig, _ := os.ReadFile(path)
	write(strings.Replace(string(orig), "one", "uno", 1), os.O_WRONLY|os.O_TRUNC)
	if rebuilt, err := ix.Extend(); err != nil || !rebuilt {
		t.Fatalf("same-size rewrite: rebuilt=%v err=%v", rebuilt, err)
	}
	// Truncated.
	write(row("a", "", "only"), os.O_WRONLY|os.O_TRUNC)
	if rebuilt, err := ix.Extend(); err != nil || !rebuilt || ix.Total() != 1 {
		t.Fatalf("truncate: rebuilt=%v err=%v total=%d", rebuilt, err, ix.Total())
	}
}

// An abandoned prompt near the start must not break rows far beyond the first bitset word.
func TestForkFollowedByManyRows(t *testing.T) {
	dir := t.TempDir()
	sid := "66666666-6666-6666-6666-666666666666"
	var sb strings.Builder
	row := func(typ, uuid, parent, text string) {
		role := typ
		content := fmt.Sprintf("%q", text)
		fmt.Fprintf(&sb, `{"type":%q,"uuid":%q,"parentUuid":%q,"sessionId":%q,"timestamp":"t","message":{"role":%q,"content":%s}}`+"\n", typ, uuid, parent, sid, role, content)
	}
	row("user", "root", "", "first")
	row("user", "old", "root", "abandoned prompt")
	row("assistant", "oldans", "old", "abandoned answer")
	row("user", "new", "root", "edited prompt")
	prev := "new"
	for i := 0; i < 200; i++ {
		id := fmt.Sprint("r", i)
		row("assistant", id, prev, fmt.Sprint("answer ", i))
		prev = id
	}
	path := filepath.Join(dir, sid+".jsonl")
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	ix := mustIndex(t, path)
	p := mustPage(t, ix, -1, 0)
	if ix.Total() != 202 || len(p.Messages) != 202 {
		t.Fatalf("total %d, page %d, want 202", ix.Total(), len(p.Messages))
	}
	if p.Messages[1].Content != "edited prompt" || p.Messages[201].Content != "answer 199" {
		t.Errorf("wrong branch: %q ... %q", p.Messages[1].Content, p.Messages[201].Content)
	}
}

func TestLongAndOversizedLines(t *testing.T) {
	dir := t.TempDir()
	sid := "44444444-4444-4444-4444-444444444444"
	path := filepath.Join(dir, sid+".jsonl")
	big := strings.Repeat("x", 700_000) // longer than the read buffer and than the cap below
	mid := strings.Repeat("y", 300_000) // longer than the read buffer, under the cap
	lines := fmt.Sprintf(`{"type":"user","uuid":"a","parentUuid":null,"sessionId":%q,"message":{"role":"user","content":%q}}`, sid, big) + "\n" +
		fmt.Sprintf(`{"type":"user","uuid":"b","parentUuid":"a","sessionId":%q,"message":{"role":"user","content":%q}}`, sid, mid) + "\n" +
		fmt.Sprintf(`{"type":"user","uuid":"c","parentUuid":"b","sessionId":%q,"message":{"role":"user","content":"after"}}`, sid) + "\r\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	ix, err := BuildIndex(path, Options{MaxLineBytes: 500_000})
	if err != nil {
		t.Fatal(err)
	}
	if ix.Lines() != 3 || ix.Total() != 2 { // the 700 KB line is over the cap: recorded, never parsed
		t.Fatalf("lines=%d total=%d, want 3 and 2", ix.Lines(), ix.Total())
	}
	p := mustPage(t, ix, -1, 0)
	if len(p.Messages) != 2 || p.Messages[0].Content != mid || p.Messages[1].Content != "after" {
		t.Fatalf("page = %d messages", len(p.Messages))
	}
}

func TestReadMeta(t *testing.T) {
	m, err := ReadMeta(claudeFixture)
	if err != nil {
		t.Fatal(err)
	}
	want := Meta{
		Provider: ProviderClaude, SessionID: "11111111-1111-1111-1111-111111111111", Cwd: `D:\proj`,
		Title: "Reading notes", FirstTimestamp: "2026-12-19T10:00:00.000Z", Model: "claude-opus-5", GitBranch: "main",
	}
	if m.LastTimestamp == "" {
		t.Error("no last timestamp")
	}
	m.LastTimestamp = ""
	if m != want {
		t.Errorf("claude meta = %+v\nwant        %+v", m, want)
	}
	c, err := ReadMeta(codexFixture)
	if err != nil {
		t.Fatal(err)
	}
	if c.Provider != ProviderCodex || c.SessionID != "019b2a10-aaaa-7bbb-8ccc-0123456789ab" || c.Cwd != `D:\proj` ||
		c.Model != "gpt-5.5" || c.Title != "The command failed." || c.Subagent ||
		c.FirstTimestamp != "2026-12-19T11:00:00.000Z" || c.LastTimestamp != "2026-12-19T11:00:18.000Z" {
		t.Errorf("codex meta = %+v", c)
	}
}

func TestTextHelpers(t *testing.T) {
	t.Run("unwrapPasted", func(t *testing.T) {
		tests := []struct{ in, want string }{
			{"plain", "plain"},
			{"<pasted_content id=\"a\">\nhello\n</pasted_content id=\"a\">", "hello"},
			{"x <pasted_content id=\"a\">one</pasted_content> y <pasted_content id=\"b\">two</pasted_content id=\"b\">", "x one y two"},
			{"<pasted_content id=\"a\">unclosed", "<pasted_content id=\"a\">unclosed"},
			{"<pasted_content id=\"a\">x</pasted_content id=\"b\">", "<pasted_content id=\"a\">x</pasted_content id=\"b\">"},
		}
		for _, tc := range tests {
			if got := unwrapPasted(tc.in); got != tc.want {
				t.Errorf("unwrapPasted(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})
	t.Run("truncate", func(t *testing.T) {
		s := strings.Repeat("é", MaxToolOutputChars+5)
		got := truncateChars(s)
		if !strings.HasSuffix(got, "… 5 more characters") || strings.Count(got, "é") != MaxToolOutputChars {
			t.Errorf("truncateChars wrong: %d bytes", len(got))
		}
		if truncateChars("short") != "short" {
			t.Error("short string changed")
		}
		nested := truncateNested([]byte(`{"a":["` + strings.Repeat("z", MaxToolOutputChars+1) + `"],"b":1}`))
		if !strings.Contains(string(nested), "1 more characters") || !strings.Contains(string(nested), `"b":1`) {
			t.Errorf("nested not capped: %.80s", nested)
		}
	})
	t.Run("cleanShellOutput", func(t *testing.T) {
		out, code := cleanShellOutput("Exit code: 2\nWall time: 1 seconds\nOutput:\nboom")
		if out != "boom" || code == nil || *code != 2 {
			t.Errorf("got %q %v", out, code)
		}
		out, code = cleanShellOutput("plain")
		if out != "plain" || code != nil {
			t.Errorf("got %q %v", out, code)
		}
	})
}

func TestScanner(t *testing.T) {
	line := []byte(`{"a":"q\"}{","b":{"c":[1,{"d":"]"}],"e":null},"f":true}`)
	var keys []string
	if !eachField(line, func(k, v []byte) bool { keys = append(keys, string(k)+"="+string(v)); return true }) {
		t.Fatal("not parsed")
	}
	want := []string{`a="q\"}{"`, `b={"c":[1,{"d":"]"}],"e":null}`, "f=true"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("keys = %q, want %q", keys, want)
	}
	for _, bad := range []string{`{"a":`, `{"a" 1}`, `[1]`, `{"a":"unterminated}`} {
		if eachField([]byte(bad), func(k, v []byte) bool { return true }) {
			t.Errorf("%q accepted", bad)
		}
	}
}
