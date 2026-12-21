package terminals

import (
	"strings"
	"testing"
)

// The permission mode reaches the CLI's command line: claude --permission-mode,
// Codex's sandbox and approval overrides; anything else is refused.
func TestPermissionModeOnTheCommandLine(t *testing.T) {
	m := NewManager()
	m.lookPath = func(name string) (string, error) { return "/bin/" + name, nil }
	cases := []struct {
		name string
		req  Request
		want string // the arguments, or "" for a refusal
	}{
		{"claude default", Request{Kind: Claude, NewSessionID: "s1"}, "--session-id s1"},
		{"claude named", Request{Kind: Claude, NewSessionID: "s1", Name: "Prove"}, "--session-id s1 --name Prove"},
		{"claude resume keeps its name", Request{Kind: Claude, Resume: "s1", Name: "Prove"}, "--resume s1"},		{"claude plan on start", Request{Kind: Claude, NewSessionID: "s1", PermissionMode: "plan"}, "--session-id s1 --permission-mode plan"},
		{"claude bypass on resume", Request{Kind: Claude, Resume: "s1", Model: "opus", PermissionMode: "bypassPermissions"},
			"--resume s1 --model opus --permission-mode bypassPermissions"},
		{"claude accept edits", Request{Kind: Claude, Resume: "s1", PermissionMode: "acceptEdits"}, "--resume s1 --permission-mode acceptEdits"},
		{"claude auto", Request{Kind: Claude, Resume: "s1", PermissionMode: "auto"}, "--resume s1 --permission-mode auto"},
		{"claude unknown mode", Request{Kind: Claude, Resume: "s1", PermissionMode: "yolo; calc"}, ""},
		{"codex default keeps config.toml", Request{Kind: Codex, Resume: "abc", PermissionMode: "default"}, "resume abc"},
		{"codex accept edits", Request{Kind: Codex, Resume: "abc", PermissionMode: "acceptEdits"},
			"resume abc -c sandbox_mode=workspace-write -c approval_policy=never"},
		{"codex bypass on start", Request{Kind: Codex, Model: "gpt-5", PermissionMode: "bypassPermissions"},
			"-m gpt-5 -c sandbox_mode=danger-full-access -c approval_policy=never"},
		{"codex has no plan mode", Request{Kind: Codex, PermissionMode: "plan"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, args, err := m.commandFor(c.req)
			if c.want == "" {
				if err == nil {
					t.Fatalf("accepted: %v", args)
				}
				return
			}
			if err != nil || strings.Join(args, " ") != c.want {
				t.Fatalf("args %q, err %v; want %q", strings.Join(args, " "), err, c.want)
			}
		})
	}
}
