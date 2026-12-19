package transcript

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const forkSrcID = "11111111-aaaa-4bbb-8ccc-000000000001"

// forkClaudeRows is a conversation with an attachment between a turn and the
// next prompt, an abandoned branch, a compaction, and rows a fork drops.
var forkClaudeRows = []string{
	`{"type":"file-history-snapshot","messageId":"u1","snapshot":{}}`,
	`{"type":"summary","summary":"old","leafUuid":"a2"}`,
	`{"type":"user","uuid":"u1","parentUuid":null,"sessionId":"` + forkSrcID + `","message":{"role":"user","content":"one"}}`,
	`{"type":"assistant","uuid":"a1","parentUuid":"u1","sessionId":"` + forkSrcID + `","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}`,
	`{"type":"attachment","uuid":"n1","parentUuid":"a1","sessionId":"` + forkSrcID + `"}`,
	`{"type":"user","uuid":"u2","parentUuid":"n1","sessionId":"` + forkSrcID + `","message":{"role":"user","content":"two"}}`,
	`{"type":"assistant","uuid":"a2","parentUuid":"u2","sessionId":"` + forkSrcID + `","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}`,
	`{"type":"user","uuid":"b1","parentUuid":"a1","sessionId":"` + forkSrcID + `","message":{"role":"user","content":"abandoned"}}`,
	`{"type":"custom-title","customTitle":"Mine","sessionId":"` + forkSrcID + `"}`,
	`{"type":"system","subtype":"compact_boundary","uuid":"c1","parentUuid":null,"logicalParentUuid":"a2","sessionId":"` + forkSrcID + `"}`,
	`{"type":"user","uuid":"u3","parentUuid":"c1","sessionId":"` + forkSrcID + `","message":{"role":"user","content":"three"}}`,
}

func writeForkRows(t *testing.T, path string, rows []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readObjects(t *testing.T, path string) []map[string]any {
	t.Helper()
	lines, _, err := readRows(path)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]map[string]any, len(lines))
	for i, l := range lines {
		if err := json.Unmarshal(l, &out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestClaudeEditPoint(t *testing.T) {
	src := filepath.Join(t.TempDir(), forkSrcID+".jsonl")
	writeForkRows(t, src, forkClaudeRows)
	for _, tc := range []struct {
		anchor, want string
		err          error
	}{
		{"u2", "a1", nil}, // past the attachment to the answer before
		{"u1", "", nil},   // the first prompt: start over
		{"b1", "a1", nil},
		{"u3", "", nil}, // a compaction ends the chain, as in CodeCLI
		{"zz", "", ErrAnchorNotFound},
	} {
		got, err := ClaudeEditPoint(src, tc.anchor)
		if got != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("%s: got %q, %v; want %q, %v", tc.anchor, got, err, tc.want, tc.err)
		}
	}
}

func TestClaudeFork(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, forkSrcID+".jsonl")
	writeForkRows(t, src, forkClaudeRows)
	for _, tc := range []struct {
		name, upTo string
		// texts are the user and assistant texts of the copy, in order; types its row types.
		types []string
		err   error
	}{
		{"cut at a prompt", "u2", []string{"file-history-snapshot", "user", "assistant", "attachment", "user"}, nil},
		{"cut at an answer", "a1", []string{"file-history-snapshot", "user", "assistant"}, nil},
		{"through a compaction", "u3", []string{"file-history-snapshot", "user", "assistant", "attachment", "user", "assistant", "system", "user"}, nil},
		{"the abandoned branch", "b1", []string{"file-history-snapshot", "user", "assistant", "user"}, nil},
		{"duplicate", "", []string{"file-history-snapshot", "user", "assistant", "attachment", "user", "assistant", "user", "system", "user"}, nil},
		{"missing", "zz", nil, ErrAnchorNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := NewUUID()
			dst := filepath.Join(dir, id+".jsonl")
			err := ClaudeFork(src, dst, id, tc.upTo)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err %v, want %v", err, tc.err)
			}
			if err != nil {
				if _, serr := os.Stat(dst); serr == nil {
					t.Fatal("a failed fork left a file")
				}
				return
			}
			rows := readObjects(t, dst)
			var types []string
			old := map[string]bool{"u1": true, "a1": true, "n1": true, "u2": true, "a2": true, "b1": true, "c1": true, "u3": true}
			uuids := map[string]bool{}
			for _, r := range rows {
				types = append(types, r["type"].(string))
				if sid, ok := r["sessionId"]; ok && sid != id {
					t.Errorf("row keeps session %v", sid)
				}
				if u, ok := r["uuid"].(string); ok {
					if old[u] {
						t.Errorf("uuid %s not remapped", u)
					}
					uuids[u] = true
				}
			}
			if strings.Join(types, ",") != strings.Join(tc.types, ",") {
				t.Fatalf("types %v, want %v", types, tc.types)
			}
			// The chain holds together under the new ids.
			for _, r := range rows {
				for _, f := range []string{"parentUuid", "logicalParentUuid", "messageId"} {
					if p, ok := r[f].(string); ok && !uuids[p] {
						t.Errorf("%s %s points outside the copy", f, p)
					}
				}
			}
			src2, _ := os.ReadFile(src)
			if strings.Count(string(src2), "\n") != len(forkClaudeRows) {
				t.Fatal("the source changed")
			}
		})
	}
	// A fork never replaces a file.
	if err := ClaudeFork(src, src, forkSrcID, ""); err == nil {
		t.Fatal("fork over the source accepted")
	}
}

const forkCodexOld = "019b2a10-0000-7000-8000-000000000001"

// forkCodexRows: three turns, a second prompt in turn t2, t3 rolled back, then t4.
var forkCodexRows = []string{
	`{"timestamp":"2026-12-19T11:00:00Z","type":"session_meta","payload":{"id":"` + forkCodexOld + `","cwd":"D:\\proj","cli_version":"0.140.0"}}`,
	`{"timestamp":"2026-12-19T11:00:01Z","type":"turn_context","payload":{"turn_id":"t1","cwd":"D:\\proj"}}`,
	`{"timestamp":"2026-12-19T11:00:02Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`,
	`{"timestamp":"2026-12-19T11:00:03Z","type":"event_msg","payload":{"type":"user_message","message":"one","kind":"plain"}}`,
	`{"timestamp":"2026-12-19T11:00:04Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}}`,
	`{"timestamp":"2026-12-19T11:00:05Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`,
	`{"timestamp":"2026-12-19T11:00:06Z","type":"turn_context","payload":{"turn_id":"t2"}}`,
	`{"timestamp":"2026-12-19T11:00:07Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`,
	`{"timestamp":"2026-12-19T11:00:08Z","type":"event_msg","payload":{"type":"user_message","message":"two","kind":"plain"}}`,
	`{"timestamp":"2026-12-19T11:00:09Z","type":"event_msg","payload":{"type":"user_message","message":"two again","kind":"plain"}}`,
	`{"timestamp":"2026-12-19T11:00:10Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t2"}}`,
	`{"timestamp":"2026-12-19T11:00:11Z","type":"turn_context","payload":{"turn_id":"t3"}}`,
	`{"timestamp":"2026-12-19T11:00:12Z","type":"event_msg","payload":{"type":"user_message","message":"three","kind":"plain"}}`,
	`{"timestamp":"2026-12-19T11:00:13Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t3"}}`,
	`{"timestamp":"2026-12-19T11:00:14Z","type":"event_msg","payload":{"type":"thread_rolled_back","num_turns":1}}`,
	`{"timestamp":"2026-12-19T11:00:15Z","type":"turn_context","payload":{"turn_id":"t4"}}`,
	`{"timestamp":"2026-12-19T11:00:16Z","type":"event_msg","payload":{"type":"user_message","message":"four","kind":"plain"}}`,
	`{"timestamp":"2026-12-19T11:00:17Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t4"}}`,
}

// codexOffset is the byte offset of row i of forkCodexRows.
func codexOffset(i int) int64 {
	var n int64
	for _, r := range forkCodexRows[:i] {
		n += int64(len(r)) + 1
	}
	return n
}

func TestCodexTurnOf(t *testing.T) {
	src := filepath.Join(t.TempDir(), "rollout.jsonl")
	writeForkRows(t, src, forkCodexRows)
	for _, tc := range []struct {
		row            int
		turn, previous string
		err            error
	}{
		{3, "t1", "", nil},
		{8, "t2", "t1", nil},
		{9, "", "", ErrNotFirstPrompt},
		{12, "", "", ErrAnchorNotFound}, // rolled back
		{16, "t4", "t2", nil},           // the retired turn is skipped
		{4, "", "", ErrAnchorNotFound},  // not a prompt
	} {
		turn, prev, err := CodexTurnOf(src, codexOffset(tc.row))
		if turn != tc.turn || prev != tc.previous || !errors.Is(err, tc.err) {
			t.Errorf("row %d: got %q %q %v; want %q %q %v", tc.row, turn, prev, err, tc.turn, tc.previous, tc.err)
		}
	}
	noTurns := filepath.Join(t.TempDir(), "old.jsonl")
	writeForkRows(t, noTurns, []string{forkCodexRows[0], `{"type":"event_msg","payload":{"type":"user_message","message":"hi","kind":"plain"}}`})
	if _, _, err := CodexTurnOf(noTurns, int64(len(forkCodexRows[0])+1)); !errors.Is(err, ErrNoTurn) {
		t.Fatalf("no turns: %v", err)
	}
}

func TestCodexFork(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "rollout.jsonl")
	writeForkRows(t, src, forkCodexRows)
	for _, tc := range []struct {
		through string
		rows    int
		err     error
	}{
		{"t1", 6, nil},
		{"t2", 11, nil}, // ends at t2's task_complete: the retired t3 and the rollback stay out
		{"t4", len(forkCodexRows), nil},
		{"", len(forkCodexRows), nil},
		{"zz", 0, ErrAnchorNotFound},
	} {
		id := NewUUIDv7(time.Now())
		dst := filepath.Join(dir, "out", id+".jsonl")
		err := CodexFork(src, dst, id, tc.through)
		if !errors.Is(err, tc.err) {
			t.Fatalf("%s: err %v", tc.through, err)
		}
		if err != nil {
			continue
		}
		rows := readObjects(t, dst)
		if len(rows) != tc.rows {
			t.Fatalf("%s: %d rows, want %d", tc.through, len(rows), tc.rows)
		}
		meta := rows[0]["payload"].(map[string]any)
		if meta["id"] != id || meta["forked_from_id"] != forkCodexOld || meta["cwd"] != `D:\proj` {
			t.Fatalf("%s: session_meta %v", tc.through, meta)
		}
	}
}

func TestCodexIDsAndRoot(t *testing.T) {
	if n, ok := CodexMessageOffset("codex-1234_2"); !ok || n != 1234 {
		t.Fatal("offset with a part")
	}
	if _, ok := CodexMessageOffset("u1"); ok {
		t.Fatal("a Claude id read as Codex")
	}
	root := filepath.Join("C:", "x", "sessions")
	if got := CodexSessionsRoot(filepath.Join(root, "2026", "12", "19", "rollout-a.jsonl")); got != root {
		t.Fatalf("root %s", got)
	}
	if got := CodexSessionsRoot(filepath.Join("C:", "flat", "r.jsonl")); got != filepath.Join("C:", "flat") {
		t.Fatalf("flat root %s", got)
	}
	id := NewUUIDv7(time.UnixMilli(0x0123456789ab))
	if !strings.HasPrefix(id, "01234567-89ab-7") || len(id) != 36 {
		t.Fatalf("v7 %s", id)
	}
}
