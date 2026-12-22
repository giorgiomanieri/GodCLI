package chat

import "testing"

func TestSwitchesModel(t *testing.T) {
	ask := SendRequest{Model: "claude-sonnet-5-6", SwitchModel: true}
	idle := &live{ready: true, state: "idle"}
	if !switchesModel("claude", idle, ask) {
		t.Fatal("idle session: restart with the model")
	}
	for name, l := range map[string]*live{
		"working": {ready: true, state: "working"}, "waiting": {ready: true, state: "waiting"},
		"starting": {}, "question": {ready: true, question: true}, "not running": nil,
	} {
		if switchesModel("claude", l, ask) {
			t.Fatal(name)
		}
	}
	// A model that comes without the person picking it (an MCP send) keeps the CLI.
	if switchesModel("claude", idle, SendRequest{Model: "claude-sonnet-5-6"}) || switchesModel("codex", idle, ask) {
		t.Fatal("only Claude, only when asked")
	}
}
