package server

import (
	"context"
	"encoding/json"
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

func TestParentAnswersPermissions(t *testing.T) {
	f := newMCPFixture(t)
	ctx := context.Background()
	fc := &fakeMCPChat{states: map[string]string{"claude/" + mcpSID2: "idle"}}
	f.m.chat = fc
	req := chat.PermissionRequest{ID: "r1", Provider: "claude", SessionID: mcpSID1, ToolName: "Bash", Input: json.RawMessage(`{"command":"rm -rf build && echo <ok>"}`)}
	if f.m.delegate(ctx, req) {
		t.Fatal("it is not nested")
	}
	if _, err := f.m.db.Exec("INSERT INTO more_nested_sessions VALUES ('claude', ?, 'claude', ?, 1, 1)", mcpSID1, mcpSID2); err != nil {
		t.Fatal(err)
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
		t.Fatal("the parent's own request, or one too long to read, was handed over")
	}

	parent, other := mcpCaller{provider: "claude", sessionID: mcpSID2, known: true}, mcpCaller{provider: "claude", sessionID: mcpSID1, known: true}
	book := fakeBook{"r1": &req}
	f.m.permissions = book
	answer := func(c mcpCaller, args string) *mcpError {
		_, e := f.m.answerPermissionTool(ctx, c, json.RawMessage(args))
		return e
	}
	if e := answer(parent, `{"id":"r1","allow":true,"reason":"x"}`); e == nil || e.code != "NOT_OPEN" {
		t.Fatalf("the user still had time to answer: %v", e)
	}
	req.Delegated = true
	for _, c := range []mcpCaller{other, {}} {
		if e := answer(c, `{"id":"r1","allow":true,"reason":"x"}`); e == nil || e.code != "NOT_PARENT_SESSION" {
			t.Fatalf("%+v: %v", c, e)
		}
	}
	if e := answer(parent, `{"id":"r1"}`); e == nil || e.code != "ALLOW_REQUIRED" {
		t.Fatal(e)
	}
	if e := answer(parent, `{"id":"r1","allow":false,"reason":"use a new folder"}`); e != nil || book["answer"].ToolName != "deny" || !strings.Contains(book["answer"].SessionID, "use a new folder") {
		t.Fatalf("%v %+v", e, book["answer"])
	}
	book["r1"] = &req
	if e := answer(parent, `{"id":"r1","allow":true,"reason":"needed"}`); e != nil || book["answer"].ToolName != "allow" {
		t.Fatalf("%v %+v", e, book["answer"])
	}

}
