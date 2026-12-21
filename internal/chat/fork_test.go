package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// forkService is a Service over a catalog of fake transcripts (no terminals: nothing is started).
func forkService(t *testing.T) (*Service, catalog.Roots) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	roots := catalog.Roots{ClaudeProjects: filepath.Join(dir, "claude", "projects"), CodexSessions: filepath.Join(dir, "codex", "sessions")}
	return New(Config{Catalog: catalog.New(db, roots), DB: db}), roots
}

func writeFile(t *testing.T, path string, rows ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestForkIndexesAndLinksTheCopy(t *testing.T) {
	s, roots := forkService(t)
	ctx := context.Background()
	const src = "22222222-aaaa-4bbb-8ccc-000000000002"
	row := func(typ, uuid, parent, text string) string {
		p := `null`
		if parent != "" {
			p = `"` + parent + `"`
		}
		return `{"type":"` + typ + `","uuid":"` + uuid + `","parentUuid":` + p + `,"sessionId":"` + src + `","cwd":"D:\\proj","timestamp":"2026-12-19T10:00:00Z","message":{"role":"` + typ + `","content":"` + text + `"}}`
	}
	writeFile(t, filepath.Join(roots.ClaudeProjects, "D--proj", src+".jsonl"),
		row("user", "u1", "", "first"), row("assistant", "a1", "u1", "answer"), row("user", "u2", "a1", "second"), row("assistant", "a2", "u2", "more"))
	const codexSrc = "019b2a10-0000-7000-8000-0000000000c1"
	writeFile(t, filepath.Join(roots.CodexSessions, "2026", "12", "19", "rollout-2026-12-19T10-00-00-"+codexSrc+".jsonl"),
		`{"timestamp":"2026-12-19T10:00:00Z","type":"session_meta","payload":{"id":"`+codexSrc+`","cwd":"D:\\proj"}}`,
		`{"timestamp":"2026-12-19T10:00:01Z","type":"turn_context","payload":{"turn_id":"t1"}}`,
		`{"timestamp":"2026-12-19T10:00:02Z","type":"event_msg","payload":{"type":"user_message","message":"hi","kind":"plain"}}`,
		`{"timestamp":"2026-12-19T10:00:03Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`,
		`{"timestamp":"2026-12-19T10:00:04Z","type":"turn_context","payload":{"turn_id":"t2"}}`,
		`{"timestamp":"2026-12-19T10:00:05Z","type":"event_msg","payload":{"type":"user_message","message":"again","kind":"plain"}}`)
	if _, err := s.cat.Scan(ctx); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, provider, session, anchor string
		messages                        int
		err                             error
	}{
		{"claude at a prompt", "claude", src, "u2", 3, nil},
		{"claude duplicate", "claude", src, "", 4, nil},
		{"claude gone", "claude", src, "nope", 0, transcript.ErrAnchorNotFound},
		// Codex keeps the whole turn of the prompt: "hi" (the cut is per turn).
		{"codex at a prompt", "codex", codexSrc, "codex-" + strconv.Itoa(len(`{"timestamp":"2026-12-19T10:00:00Z","type":"session_meta","payload":{"id":"`+codexSrc+`","cwd":"D:\\proj"}}`)+1+len(`{"timestamp":"2026-12-19T10:00:01Z","type":"turn_context","payload":{"turn_id":"t1"}}`)+1), 1, nil},
		{"codex not a message id", "codex", codexSrc, "u1", 0, transcript.ErrAnchorNotFound},
		{"unknown session", "claude", "33333333-0000-4000-8000-000000000000", "", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := s.Fork(ctx, tc.provider, tc.session, tc.anchor, "")
			if tc.name == "unknown session" {
				if err == nil {
					t.Fatal("fork of a session with no transcript accepted")
				}
				return
			}
			if !errors.Is(err, tc.err) {
				t.Fatalf("err %v, want %v", err, tc.err)
			}
			if err != nil {
				return
			}
			if id == tc.session || s.cat.Path(ctx, tc.provider, id) == "" {
				t.Fatalf("fork %q not indexed", id)
			}
			page, err := s.cat.Messages(ctx, tc.provider, id, 50, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Messages) != tc.messages {
				t.Fatalf("%d messages in the fork, want %d", len(page.Messages), tc.messages)
			}
			prev, _, err := s.Links(ctx, tc.provider, id)
			if err != nil || len(prev) != 1 || prev[0].SessionID != tc.session || prev[0].Reason != "fork" {
				t.Fatalf("links %v %v", prev, err)
			}
		})
	}
}

func TestEditRefusesWhatItCannotReplace(t *testing.T) {
	s, _ := forkService(t)
	ctx := context.Background()
	if _, _, err := s.Edit(ctx, EditRequest{Provider: "claude", SessionID: "x", Text: "hi"}); err == nil {
		t.Fatal("edit without a message accepted")
	}
	s.running[key{"claude", "busy-1"}] = &live{state: "working"}
	if _, _, err := s.Edit(ctx, EditRequest{Provider: "claude", SessionID: "busy-1", Anchor: "u1", Text: "hi"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy session: %v", err)
	}
	if _, _, err := s.Edit(ctx, EditRequest{Provider: "cursor", SessionID: "c-1", Anchor: "u1", Text: "hi"}); err == nil {
		t.Fatal("edit of a session with no transcript accepted")
	}
}

// A fork asked from a tab in another folder (a project's cloud copy, a worktree)
// goes on there: it is written in that project's folder and listed under it.
func TestForkGoesOnInTheTabsFolder(t *testing.T) {
	s, roots := forkService(t)
	ctx := context.Background()
	other := t.TempDir()
	const src = "44444444-aaaa-4bbb-8ccc-000000000004"
	row := func(typ, uuid, parent, cwd string) string {
		p := `null`
		if parent != "" {
			p = `"` + parent + `"`
		}
		c, _ := json.Marshal(cwd)
		return `{"type":"` + typ + `","uuid":"` + uuid + `","parentUuid":` + p + `,"sessionId":"` + src + `","cwd":` + string(c) + `,"timestamp":"2026-12-19T10:00:00Z","message":{"role":"` + typ + `","content":"x"}}`
	}
	writeFile(t, filepath.Join(roots.ClaudeProjects, "D--proj", src+".jsonl"),
		row("user", "u1", "", `D:\proj`), row("assistant", "a1", "u1", `D:\proj\sub`), row("user", "u2", "a1", `C:\elsewhere`))
	const codexSrc = "019b2a10-0000-7000-8000-0000000000c4"
	writeFile(t, filepath.Join(roots.CodexSessions, "2026", "12", "19", "rollout-2026-12-19T10-00-00-"+codexSrc+".jsonl"),
		`{"timestamp":"2026-12-19T10:00:00Z","type":"session_meta","payload":{"id":"`+codexSrc+`","cwd":"D:\\proj"}}`,
		`{"timestamp":"2026-12-19T10:00:01Z","type":"turn_context","payload":{"turn_id":"t1","cwd":"D:\\proj"}}`,
		`{"timestamp":"2026-12-19T10:00:02Z","type":"event_msg","payload":{"type":"user_message","message":"hi","kind":"plain"}}`)
	if _, err := s.cat.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"claude", "codex"} {
		id := src
		if provider == "codex" {
			id = codexSrc
		}
		fork, err := s.Fork(ctx, provider, id, "", other)
		if err != nil {
			t.Fatal(provider, err)
		}
		path := s.cat.Path(ctx, provider, fork)
		if provider == "claude" && filepath.Dir(path) != filepath.Join(roots.ClaudeProjects, claudeProjectName(other)) {
			t.Fatalf("claude fork written in %s", path)
		}
		list, err := s.cat.Sessions(ctx, filepath.Clean(other), 10)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, x := range list {
			found = found || x.ID == fork
		}
		if !found {
			t.Fatalf("%s fork not listed under %s: %+v", provider, other, list)
		}
		data, _ := os.ReadFile(path)
		if provider == "claude" && (!strings.Contains(string(data), strings.ReplaceAll(filepath.Join(other, "sub"), `\`, `\\`)) || !strings.Contains(string(data), `C:\\elsewhere`)) {
			t.Fatalf("cwd not moved, or a folder outside the project moved:\n%s", data)
		}
	}
	// The same folder, or one that does not exist, changes nothing.
	same, err := s.Fork(ctx, "claude", src, "", `D:\proj`)
	if err != nil || filepath.Dir(s.cat.Path(ctx, "claude", same)) != filepath.Join(roots.ClaudeProjects, "D--proj") {
		t.Fatalf("same folder: %v %s", err, s.cat.Path(ctx, "claude", same))
	}
}
