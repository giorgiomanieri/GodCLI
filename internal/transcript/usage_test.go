package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

const usageSID = "55555555-5555-5555-5555-555555555555"

func cUser(uuid, parent, ts, text string) string {
	p := "null"
	if parent != "" {
		p = `"` + parent + `"`
	}
	return `{"type":"user","uuid":"` + uuid + `","parentUuid":` + p + `,"sessionId":"` + usageSID + `","cwd":"D:\\x","timestamp":"` + ts + `","message":{"role":"user","content":"` + text + `"}}`
}

func cAssistant(uuid, parent, ts, model, usage string, sidechain bool) string {
	side := ""
	if sidechain {
		side = `"isSidechain":true,`
	}
	return `{"type":"assistant","uuid":"` + uuid + `","parentUuid":"` + parent + `",` + side + `"sessionId":"` + usageSID + `","timestamp":"` + ts + `","message":{"role":"assistant","id":"msg_` + uuid + `","model":"` + model + `","content":[{"type":"text","text":"answer ` + uuid + `"}],"usage":` + usage + `}}`
}

func readFirstPage(t *testing.T, path string) Page {
	t.Helper()
	ix, err := BuildIndex(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	page, err := ix.ReadPage(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestClaudeContextAndCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, usageSID+".jsonl")
	t1 := "2026-12-19T10:00:00.000Z"
	writeLines(t, path,
		cUser("u1", "", "2026-12-19T09:59:00.000Z", "hello"),
		cAssistant("a1", "u1", t1, "claude-opus-4-5",
			`{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":1000,"cache_creation_input_tokens":500,"cache_creation":{"ephemeral_5m_input_tokens":500,"ephemeral_1h_input_tokens":0}}`, false),
		cAssistant("s1", "a1", "2026-12-19T10:00:30.000Z", "claude-haiku-4-5", `{"input_tokens":99999,"output_tokens":1}`, true),
		cUser("u2", "a1", "2026-12-19T10:01:00.000Z", "again"),
		cAssistant("a2", "u2", "2026-12-19T10:01:05.000Z", "<synthetic>", `{"input_tokens":0,"output_tokens":0}`, false),
	)
	page := readFirstPage(t, path)
	if page.Context == nil || page.Context.Used != 1510 || page.Context.Total != 200000 {
		t.Fatalf("context %+v", page.Context)
	}
	want, _ := time.Parse(time.RFC3339, t1)
	if page.Cache == nil || page.Cache.LastRequestAt != want.UnixMilli() || page.Cache.TTLMs != 300000 {
		t.Fatalf("cache %+v", page.Cache)
	}

	// The newest response wrote no cache: the last write (1 hour) decides; a big context is 1M.
	writeLines(t, path,
		cUser("u1", "", "2026-12-19T09:59:00.000Z", "hello"),
		cAssistant("a1", "u1", t1, "claude-opus-4-5",
			`{"input_tokens":10,"cache_creation_input_tokens":500,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":500}}`, false),
		cUser("u2", "a1", "2026-12-19T10:01:00.000Z", "again"),
		cAssistant("a2", "u2", "2026-12-19T10:02:00.000Z", "claude-opus-4-5",
			`{"input_tokens":5,"cache_read_input_tokens":250000,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}`, false),
	)
	page = readFirstPage(t, path)
	if page.Context == nil || page.Context.Used != 250005 || page.Context.Total != 1000000 {
		t.Fatalf("big context %+v", page.Context)
	}
	if page.Cache == nil || page.Cache.TTLMs != 3600000 {
		t.Fatalf("cache after a read-only response %+v", page.Cache)
	}

	// Back under 200k after a compaction that started past it: still the 1M window.
	writeLines(t, path,
		cUser("u1", "", "2026-12-19T09:59:00.000Z", "hello"),
		`{"type":"system","subtype":"compact_boundary","uuid":"cb","parentUuid":null,"timestamp":"2026-12-19T10:00:00.000Z","sessionId":"`+usageSID+`","compactMetadata":{"trigger":"auto","preTokens":367165}}`,
		cUser("u2", "cb", "2026-12-19T10:01:00.000Z", "again"),
		cAssistant("a2", "u2", "2026-12-19T10:02:00.000Z", "claude-opus-5-5",
			`{"input_tokens":5,"cache_read_input_tokens":125000,"cache_creation_input_tokens":0}`, false),
	)
	page = readFirstPage(t, path)
	if page.Context == nil || page.Context.Total != 1000000 {
		t.Fatalf("context after a big compaction %+v", page.Context)
	}

	// No usage at all: nothing is said.
	writeLines(t, path, cUser("u1", "", t1, "hello"))
	if page := readFirstPage(t, path); page.Context != nil || page.Cache != nil {
		t.Fatalf("without responses: %+v %+v", page.Context, page.Cache)
	}
}

func TestCodexContextIsTokenUsage(t *testing.T) {
	matches, _ := filepath.Glob("testdata/codex/*.jsonl")
	found := false
	for _, m := range matches {
		page := readFirstPage(t, m)
		if page.TokenUsage != nil {
			found = true
			if page.Context == nil || *page.Context != *page.TokenUsage || page.Cache != nil {
				t.Fatalf("%s: context %+v, token usage %+v, cache %+v", m, page.Context, page.TokenUsage, page.Cache)
			}
		}
	}
	if !found {
		t.Skip("no Codex fixture records token_count")
	}
}

func TestSearchTextKeepsOnlyTurns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, usageSID+".jsonl")
	writeLines(t, path,
		cUser("u1", "", "2026-12-19T09:00:00.000Z", "Come attivo la modalità scura?"),
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","sessionId":"`+usageSID+`","timestamp":"2026-12-19T09:00:01.000Z","message":{"role":"assistant","model":"m","content":[{"type":"thinking","thinking":"pensiero nascosto"},{"type":"text","text":"Dalle impostazioni."},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"comando segreto"}}]}}`,
		`{"type":"user","uuid":"r1","parentUuid":"a1","sessionId":"`+usageSID+`","timestamp":"2026-12-19T09:00:02.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"uscita del tool"}]}}`,
		`{"type":"user","uuid":"x1","parentUuid":null,"sessionId":"other","timestamp":"2026-12-19T09:00:03.000Z","message":{"role":"user","content":"altra sessione"}}`,
		cUser("u2", "r1", "2026-12-19T09:00:04.000Z", "<system-reminder>nota</system-reminder>"),
	)
	text, err := SearchText(path, "", "", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if text != "Come attivo la modalità scura?\nDalle impostazioni." {
		t.Fatalf("text %q", text)
	}
	if short, _ := SearchText(path, "", "", 12); short != "Come attivo " && short != "Come attivo" {
		t.Fatalf("cut text %q", short)
	}
	for _, m := range []string{"testdata/codex/rollout-2026-12-19T11-00-00-019b2a10-aaaa-7bbb-8ccc-0123456789ab.jsonl"} {
		text, err := SearchText(m, ProviderCodex, "", 1<<20)
		if err != nil || strings.TrimSpace(text) == "" {
			t.Fatalf("codex text %q %v", text, err)
		}
	}
}
