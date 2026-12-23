package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSanitizeRemovesKeys(t *testing.T) {
	got := sanitize("  ciao\r\nmondo\x1b[201~\x03 fine\t!  ")
	if got != "ciao\nmondo[201~ fine\t!" {
		t.Fatalf("sanitize: %q", got)
	}
}

func TestHookSettingsRouteEveryEventToGodCLI(t *testing.T) {
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
				Async   bool   `json:"async"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(HookSettings(`C:\Program Files\GodCLI\godcli.exe`), &s); err != nil {
		t.Fatal(err)
	}
	p := s.Hooks["PermissionRequest"][0].Hooks[0]
	if p.Command != `"C:/Program Files/GodCLI/godcli.exe" hook` || p.Timeout != 86400 || p.Async {
		t.Fatalf("PermissionRequest hook: %+v", p)
	}
	if !s.Hooks["PreToolUse"][0].Hooks[0].Async {
		t.Fatal("activity hooks must not hold the tool")
	}
	// Without spaces the path goes unquoted, which PowerShell runs as well as Bash.
	if c := hookCommand(`C:\Users\celia\AppData\Local\Programs\GodCLI\godcli.exe`); c != "C:/Users/celia/AppData/Local/Programs/GodCLI/godcli.exe hook" {
		t.Fatalf("command: %q", c)
	}
}

func TestAlwaysAllowRules(t *testing.T) {
	req := PermissionRequest{ToolName: "Bash", Input: json.RawMessage(`{"command":"npm test"}`)}
	var rules []map[string]any
	json.Unmarshal(AlwaysAllowRules(req), &rules)
	if rules[0]["destination"] != "localSettings" || !strings.Contains(string(AlwaysAllowRules(req)), "npm test") {
		t.Fatalf("bash rule: %v", rules)
	}
	req.Suggestions = json.RawMessage(`[{"type":"addRules","destination":"userSettings","rules":[{"toolName":"Read"}]},{"type":"setMode","mode":"acceptEdits","destination":"session"}]`)
	json.Unmarshal(AlwaysAllowRules(req), &rules)
	if len(rules) != 1 || rules[0]["destination"] != "localSettings" {
		t.Fatalf("suggested rules: %v", rules)
	}
}

func TestPermissionsLifecycle(t *testing.T) {
	p := NewPermissions()
	req, answer := p.Open(PermissionRequest{Provider: "claude", SessionID: "s1", ToolName: "Bash"})
	if len(p.ForSession("claude", "s1")) != 1 || len(p.ForSession("claude", "s2")) != 0 {
		t.Fatal("ForSession")
	}
	if _, ok := p.Answer(req.ID, &Decision{Behavior: "allow"}); !ok {
		t.Fatal("answer refused")
	}
	if d := <-answer; d.Behavior != "allow" {
		t.Fatal("wrong decision")
	}
	if _, ok := p.Answer(req.ID, &Decision{Behavior: "allow"}); ok {
		t.Fatal("answered twice")
	}
}

// A chat beside the first one is followed too, without taking its place.
func TestBusFollowsTheSideSession(t *testing.T) {
	b := NewBus()
	c, done := b.Connect()
	defer done()
	c.Watch("claude", "main")
	c.WatchSide("claude", "side")
	for _, id := range []string{"main", "side", "other"} {
		b.ToWatchers("claude", id, Event{"type": id})
	}
	if len(c.Out) != 2 {
		t.Fatalf("%d events", len(c.Out))
	}
	if w := b.Watched(); !w[[2]string{"claude", "main"}] || !w[[2]string{"claude", "side"}] {
		t.Fatalf("watched: %v", w)
	}
	c.WatchSide("", "")
	if w := b.Watched(); len(w) != 1 {
		t.Fatalf("watched: %v", w)
	}
}

func TestBusSendsMessagesOnlyToWatchers(t *testing.T) {
	b := NewBus()
	a, closeA := b.Connect()
	defer closeA()
	c, closeC := b.Connect()
	defer closeC()
	a.Watch("claude", "s1")
	b.ToWatchers("claude", "s1", Event{"type": "messages"})
	b.Broadcast(Event{"type": "activity"})
	if len(a.Out) != 2 || len(c.Out) != 1 {
		t.Fatalf("a got %d, c got %d", len(a.Out), len(c.Out))
	}
	if w := b.Watched(); !w[[2]string{"claude", "s1"}] || len(w) != 1 {
		t.Fatalf("watched: %v", w)
	}
}

func TestPermissionRequestIsHeldUntilAnswered(t *testing.T) {
	s := New(Config{HookToken: "t"})
	s.byTerminal["term1"] = key{"claude", "s1"}
	s.running[key{"claude", "s1"}] = &live{terminalID: "term1"}
	client, done := s.Bus.Connect()
	defer done()

	out := make(chan []byte, 1)
	go func() {
		out <- s.HandleHook(context.Background(), "PermissionRequest", map[string]any{
			"godcli_terminal_id": "term1", "session_id": "s1", "tool_name": "Bash",
			"tool_input": map[string]any{"command": "ls"},
		})
	}()
	var req PermissionRequest
	deadline := time.After(5 * time.Second)
	for req.ID == "" {
		select {
		case data := <-client.Out:
			var e struct {
				Type    string            `json:"type"`
				Request PermissionRequest `json:"request"`
			}
			json.Unmarshal(data, &e)
			if e.Type == "permission" {
				req = e.Request
			}
		case <-deadline:
			t.Fatal("no permission event")
		}
	}
	s.Permissions.Answer(req.ID, &Decision{Behavior: "deny", Message: "no"})
	got := string(<-out)
	if !strings.Contains(got, `"behavior":"deny"`) || !strings.Contains(got, `"hookEventName":"PermissionRequest"`) {
		t.Fatalf("hook output: %s", got)
	}
}

func TestHooksFromUnknownTerminalsAreIgnored(t *testing.T) {
	s := New(Config{HookToken: "t"})
	if out := s.HandleHook(context.Background(), "PermissionRequest", map[string]any{"godcli_terminal_id": "other", "tool_name": "Bash"}); out != nil {
		t.Fatal("a terminal GodCLI did not start got a decision")
	}
}
