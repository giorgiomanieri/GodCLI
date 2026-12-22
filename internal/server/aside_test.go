package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestFinishedCodexLeavesTheLists(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	roots := catalog.Roots{ClaudeProjects: filepath.Join(root, "claude"), CodexSessions: filepath.Join(root, "codex")}
	const parent, child = "99999999-9999-4999-8999-999999999999", "01a29c4a-0000-7000-8000-000000000001"
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	claude := filepath.Join(roots.ClaudeProjects, "p", parent+".jsonl")
	codex := filepath.Join(roots.CodexSessions, "2026", "12", "22", "rollout-2026-12-22T09-00-00-"+child+".jsonl")
	add := func(path, line string) {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(f, line)
		f.Close()
	}
	turn := func(what string) {
		add(codex, `{"timestamp":"`+now+`","type":"event_msg","payload":{"type":"`+what+`","turn_id":"t"}}`)
	}
	add(claude, `{"type":"user","uuid":"u","parentUuid":null,"sessionId":"`+parent+`","cwd":"D:\\main","timestamp":"`+now+`","message":{"role":"user","content":"go"}}`)
	add(codex, `{"timestamp":"`+now+`","type":"session_meta","payload":{"id":"`+child+`","timestamp":"`+now+`","cwd":"D:\\main","originator":"codex_exec"}}`)
	turn("task_started")
	add(codex, `{"timestamp":"`+now+`","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"work"}]}}`)
	cat := catalog.New(db, roots)
	if _, err := cat.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	st := sidebar.New(db)
	c, p := sidebar.Ref{Provider: "codex", ID: child}, sidebar.Ref{Provider: "claude", ID: parent}
	if did, err := st.AutoNest(ctx, c, p); err != nil || !did {
		t.Fatal(did, err)
	}
	open, changes := false, 0
	a := &aside{store: st, cat: cat, open: func(_, _ string) bool { return open }, changed: func() { changes++ }}
	listed := func(step string, want int) {
		t.Helper()
		a.sweep(ctx)
		list, err := cat.Sessions(ctx, `D:\main`, 0)
		if err != nil || len(list) != want {
			t.Fatalf("%s: %d sessions, want %d (%v)", step, len(list), want, err)
		}
		if ps, _ := cat.Projects(ctx); len(ps) != 1 || ps[0].Sessions != want {
			t.Fatalf("%s: projects %+v", step, ps)
		}
	}
	listed("at work", 2)
	turn("task_complete")
	listed("finished", 1)
	listed("nothing new", 1)
	if changes != 1 {
		t.Errorf("told the interface %d times", changes)
	}
	// Not the trash: it can be opened, and no purge takes it.
	if s, err := cat.Session(ctx, "codex", child); err != nil || s.Archived {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := cat.PurgeTrash(ctx, time.Time{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(codex); err != nil {
		t.Fatal("the purge deleted it")
	}
	turn("task_started")
	listed("gone on", 2)
	turn("task_complete")
	open = true
	listed("open in GodCLI", 2)
	open = false
	listed("closed", 1)
	if err := st.Unnest(ctx, c); err != nil {
		t.Fatal(err)
	}
	listed("taken out by the person", 2)
}
