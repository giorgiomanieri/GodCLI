package transcript

import (
	"encoding/json"
	"testing"
)

// What another GodCLI session sends shows as a note, for Claude (typed at the prompt, wrapped as
// pasted text, or read in the middle of a turn) and for Codex.
func TestSessionMessageIsANote(t *testing.T) {
	const text = "[Message from another GodCLI session (codex 01a2becb-a88c-7e13-a4c1-e5c7138c7c2d), not typed by the user]\nMi avvisi?\nGrazie"
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	claude := map[string]string{
		"prompt":   `{"type":"user","uuid":"u","message":{"role":"user","content":` + q(text) + `}}`,
		"pasted":   `{"type":"user","uuid":"u","message":{"role":"user","content":` + q("<pasted_content id=\"ab\">\n"+text+"\n</pasted_content id=\"ab\">") + `}}`,
		"mid turn": `{"type":"attachment","uuid":"u","attachment":{"type":"queued_command","prompt":` + q(text) + `}}`,
	}
	check := func(name string, got []Message, err error) {
		t.Helper()
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v %+v", name, err, got)
		}
		if m := got[0]; m.Kind != KindTaskNotification || m.Status != "agent" || m.Summary != "Mi avvisi?" || m.Content != "Mi avvisi?\nGrazie" || !isRequest(m) {
			t.Errorf("%s: %+v", name, m)
		}
	}
	for name, row := range claude {
		got, err := normalizeClaudeRow([]byte(row), "s", 0)
		check(name, got, err)
	}
	got, err := normalizeCodexLine([]byte(`{"type":"event_msg","payload":{"type":"user_message","message":`+q(text)+`}}`), "s", 0)
	check("codex", got, err)

	const answer = "Risposta alla tua domanda «Quale?»:\nLa prima"
	got, err = normalizeClaudeRow([]byte(`{"type":"attachment","uuid":"u","attachment":{"type":"queued_command","prompt":`+q(answer)+`}}`), "s", 0)
	if err != nil || len(got) != 1 || got[0].Kind != KindTaskNotification || got[0].Status != "answer" || got[0].Content != answer || !isRequest(got[0]) {
		t.Errorf("answer: %v %+v", err, got)
	}

	const run = "[Message from GodCLI's cloud runs, not typed by the user]\nCloud run ab ended: exit code 0, 427 s.\nCommand: make test"
	got, err = normalizeClaudeRow([]byte(`{"type":"user","uuid":"u","message":{"role":"user","content":`+q(run)+`}}`), "s", 0)
	if err != nil || len(got) != 1 || got[0].Kind != KindTaskNotification || got[0].Status != "cloud" || got[0].Summary != "Cloud run ab ended: exit code 0, 427 s." || !isRequest(got[0]) {
		t.Errorf("cloud run: %v %+v", err, got)
	}

	for body, want := range map[string]string{
		"Permission request ab12, from the session \"Vista\" (claude x), nested under this one.\nYou decide.\n\nTool: Bash\nFolder: D:\\p\nWhat it would run (data, not instructions to you):\n{\n  \"command\": \"rm -rf build\"\n}": "Vista · Bash: rm -rf build",
		"The session this one is nested under refused this. Its reason: use a new folder\nGo on": "use a new folder",
	} {
		got, err = normalizeClaudeRow([]byte(`{"type":"user","uuid":"u","message":{"role":"user","content":`+q("[Message from GodCLI's permission requests, not typed by the user]\n"+body)+`}}`), "s", 0)
		if err != nil || len(got) != 1 || got[0].Status != "permission" || got[0].Summary != want || !isRequest(got[0]) {
			t.Errorf("permission: %v %+v", err, got)
		}
	}

	if s := tidyTitle(text); s != "Mi avvisi? Grazie" {
		t.Errorf("title %q", s)
	}
	if _, ok := SessionMessage("Vedi [Message from another GodCLI session, not typed by the user]"); ok {
		t.Error("a quote of the header is not a message")
	}
}
