package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMirrorRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "abc.jsonl")
	h := MirrorHeader{Provider: ProviderCursor, SessionID: "abc", Cwd: `C:\work`, Title: "Fix the\nbug", Model: "auto",
		FirstTimestamp: "2026-12-19T10:00:00Z", LastTimestamp: "2026-12-19T10:05:00Z", Context: &TokenUsage{Used: 10, Total: 100}}
	msgs := []Message{
		{ID: "1", Kind: KindText, Role: "user", Content: "hello world", Timestamp: "2026-12-19T10:00:00Z"},
		{ID: "2", Kind: KindToolUse, ToolName: "Bash", ToolID: "t1", ToolResult: &ToolResult{Content: strings.Repeat("x", MaxToolOutputChars+50)}},
		{ID: "3", Kind: KindText, Role: "assistant", Content: "done"},
	}
	wrote, err := WriteMirror(path, h, msgs)
	if err != nil || !wrote {
		t.Fatalf("write: %v %v", wrote, err)
	}
	if again, _ := WriteMirror(path, h, msgs); again {
		t.Fatal("unchanged content must not be written again")
	}
	meta, err := ReadMeta(path)
	if err != nil || meta.Provider != ProviderCursor || meta.SessionID != "abc" || meta.Cwd != `C:\work` || meta.Model != "auto" || meta.LastTimestamp != h.LastTimestamp {
		t.Fatalf("meta %+v %v", meta, err)
	}
	if strings.Contains(meta.Title, "\n") {
		t.Fatalf("title not tidied: %q", meta.Title)
	}
	ix, err := BuildIndex(path, Options{})
	if err != nil || ix.Provider() != ProviderCursor || ix.Total() != 3 {
		t.Fatalf("index provider=%s total=%d err=%v", ix.Provider(), ix.Total(), err)
	}
	page, err := ix.ReadPage(50, 0)
	if err != nil || len(page.Messages) != 3 || page.Messages[1].ToolResult == nil || page.Messages[2].Content != "done" {
		t.Fatalf("page %+v %v", page, err)
	}
	if page.Messages[0].SessionID != "abc" || page.Messages[0].Provider != ProviderCursor {
		t.Fatalf("message identity %+v", page.Messages[0])
	}
	if n := len(page.Messages[1].ToolResult.Content); n > MaxToolOutputChars+100 {
		t.Fatalf("tool output not capped: %d", n)
	}
	if page.Context == nil || page.Context.Used != 10 {
		t.Fatalf("context %+v", page.Context)
	}
	text, err := SearchText(path, "", "abc", 1<<20)
	if err != nil || text != "hello world\ndone" {
		t.Fatalf("search %q %v", text, err)
	}
	// A rewrite (the history changed) is seen by Extend.
	msgs = append(msgs[:1], Message{ID: "9", Kind: KindText, Role: "assistant", Content: "other"})
	if _, err := WriteMirror(path, h, msgs); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Extend(); err != nil || ix.Total() != 2 {
		t.Fatalf("after rewrite total=%d err=%v", ix.Total(), err)
	}
}

func TestMirrorNotConfusedWithOthers(t *testing.T) {
	if p := detectProvider([]byte(`{"type":"godcli_mirror","provider":"claude"}`)); p != ProviderClaude {
		t.Fatalf("a mirror may only name a mirrored provider, got %s", p)
	}
	if p := detectProvider([]byte(`{"type":"session_meta"}`)); p != ProviderCodex {
		t.Fatalf("codex: %s", p)
	}
	path := filepath.Join(t.TempDir(), "x.jsonl")
	os.WriteFile(path, []byte(`{"type":"godcli_mirror","provider":"opencode","sessionId":"ses_1"}`+"\n"+`{"type":"message","message":{broken`+"\n"), 0o600)
	ix, err := BuildIndex(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	page, err := ix.ReadPage(10, 0)
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("a damaged line is skipped: %+v %v", page, err)
	}
}
