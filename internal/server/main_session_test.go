package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/chat"
)

type fakeBook map[string]*chat.PermissionRequest

func (b fakeBook) Get(id string) (chat.PermissionRequest, bool) {
	if r := b[id]; r != nil {
		return *r, true
	}
	return chat.PermissionRequest{}, false
}

func (b fakeBook) Answer(id string, d *chat.Decision) (chat.PermissionRequest, bool) {
	r, ok := b.Get(id)
	delete(b, id)
	b["answer"] = &chat.PermissionRequest{ToolName: d.Behavior, SessionID: d.Message}
	return r, ok
}

func TestMainSession(t *testing.T) {
	f := newMCPFixture(t)
	ctx := context.Background()
	fc := &fakeMCPChat{states: map[string]string{"claude/" + mcpSID2: "idle"}}
	f.m.chat = fc
	req := chat.PermissionRequest{ID: "r1", Provider: "claude", SessionID: mcpSID1, ToolName: "Bash", Input: json.RawMessage(`{"command":"rm -rf build && echo <ok>"}`)}
	if f.m.delegate(ctx, req) {
		t.Fatal("no main session was chosen")
	}
	if e := f.m.setMain(ctx, "claude", mcpSID2, true); e != nil {
		t.Fatal(e)
	}
	if !f.m.delegate(ctx, req) || len(fc.sends) != 1 {
		t.Fatalf("not handed over: %+v", fc.sends)
	}
	if s := fc.sends[0]; s.SessionID != mcpSID2 || !strings.Contains(s.Text, "GodCLI's permission requests, not typed") || !strings.Contains(s.Text, "rm -rf build && echo <ok>") || !strings.Contains(s.Text, "r1") {
		t.Fatalf("%+v", s)
	}
	own := req
	own.SessionID = mcpSID2
	long := req
	long.Input, _ = json.Marshal(map[string]string{"command": strings.Repeat("x", maxDelegated)})
	if f.m.delegate(ctx, own) || f.m.delegate(ctx, long) {
		t.Fatal("its own request, or one too long to read, was handed over")
	}

	main, other := mcpCaller{provider: "claude", sessionID: mcpSID2, known: true}, mcpCaller{provider: "claude", sessionID: mcpSID1, known: true}
	book := fakeBook{"r1": &req}
	f.m.permissions = book
	answer := func(c mcpCaller, args string) *mcpError {
		_, e := f.m.answerPermissionTool(ctx, c, json.RawMessage(args))
		return e
	}
	if e := answer(main, `{"id":"r1","allow":true,"reason":"x"}`); e == nil || e.code != "NOT_OPEN" {
		t.Fatalf("the user still had time to answer: %v", e)
	}
	req.Delegated = true
	for _, c := range []mcpCaller{other, {}} {
		if e := answer(c, `{"id":"r1","allow":true,"reason":"x"}`); e == nil || e.code != "NOT_MAIN_SESSION" {
			t.Fatalf("%+v: %v", c, e)
		}
	}
	if e := answer(main, `{"id":"r1"}`); e == nil || e.code != "ALLOW_REQUIRED" {
		t.Fatal(e)
	}
	if e := answer(main, `{"id":"r1","allow":false,"reason":"use a new folder"}`); e != nil || book["answer"].ToolName != "deny" || !strings.Contains(book["answer"].SessionID, "use a new folder") {
		t.Fatalf("%v %+v", e, book["answer"])
	}
	book["r1"] = &req
	if e := answer(main, `{"id":"r1","allow":true,"reason":"needed"}`); e != nil || book["answer"].ToolName != "allow" {
		t.Fatalf("%v %+v", e, book["answer"])
	}

	// A worktree outside the project's folder still belongs to it.
	wt := filepath.Join(filepath.Dir(f.project), "wt")
	os.MkdirAll(wt, 0o755)
	os.MkdirAll(filepath.Join(f.project, ".git", "worktrees", "wt"), 0o755)
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.ToSlash(filepath.Join(f.project, ".git", "worktrees", "wt"))+"\n"), 0o644)
	if s, ok := mainOf(ctx, f.m.db, wt); !ok || s.SessionID != mcpSID2 {
		t.Fatalf("worktree: %+v", s)
	}
	if _, ok := mainOf(ctx, f.m.db, filepath.Dir(f.project)); ok {
		t.Fatal("another folder has no main session")
	}
	if e := f.m.setMain(ctx, "claude", mcpSID2, false); e != nil || f.m.delegate(ctx, req) {
		t.Fatal("still the main session", e)
	}
}
