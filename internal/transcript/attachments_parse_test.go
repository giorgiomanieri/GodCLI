package transcript

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParseAttachments(t *testing.T) {
	text := "what changed?\n\nImmagini allegate (aprile con lo strumento di lettura dei file):\n- C:\\home\\assets\\1797717455545-9f33cf91aa8ec6e9.png\n- D:/x/b.JPG\n<files_input>\nThe user attached 1 file(s).\n1. D:/x/a.txt (original name: a.txt)\n</files_input>"
	got, files, images := parseAttachments(text)
	if got != "what changed?" {
		t.Errorf("text = %q", got)
	}
	if want := []File{{Path: "D:/x/a.txt", Name: "a.txt"}}; !reflect.DeepEqual(files, want) {
		t.Errorf("files = %+v", files)
	}
	want := []Image{{Path: "C:/home/assets/1797717455545-9f33cf91aa8ec6e9.png", MediaType: "image/png"}, {Path: "D:/x/b.JPG", MediaType: "image/jpeg"}}
	if !reflect.DeepEqual(images, want) {
		t.Errorf("images = %+v", images)
	}
	// GodCLI sends wrap the text in <pasted_content>.
	wrapped := "\n\n<pasted_content id=\"9ac5\">\nhi\n\nImmagini allegate (aprile con lo strumento di lettura dei file):\n- C:/a/1797717455545-9f33cf91aa8ec6e9.png\n</pasted_content id=\"9ac5\">\n"
	if got, _, images := parseAttachments(wrapped); got != "hi" || len(images) != 1 {
		t.Errorf("wrapped = %q, %+v", got, images)
	}
	// Text that only mentions the heading in the middle is left alone.
	plain := "Immagini allegate (aprile con lo strumento di lettura dei file):\n- a.png\nand more text"
	if got, _, images := parseAttachments(plain); got != plain || images != nil {
		t.Errorf("plain = %q, %+v", got, images)
	}
}

func TestTaskNotice(t *testing.T) {
	n, ok := taskNotice("<task-notification>\n<task-id>x</task-id>\n<status>completed</status>\n<summary>Background command \"build\" completed (exit code 0)</summary>\n</task-notification>")
	if !ok || n.Kind != KindTaskNotification || n.Summary != `Background command "build" completed (exit code 0)` || n.Status != "info" {
		t.Fatalf("%+v %v", n, ok)
	}
	if _, ok := taskNotice("ciao <task-notification>"); ok {
		t.Fatal("text that only mentions the tag")
	}
}

func TestAgentMessageIsANote(t *testing.T) {
	n, ok := notice("<agent-message from=\"ab12\">\nPrimo pezzo pronto.\nSecondo in corso.\n</agent-message>")
	if !ok || n.Status != "agent" || n.Summary != "Primo pezzo pronto." || n.Content != "Primo pezzo pronto.\nSecondo in corso." {
		t.Fatalf("%+v %v", n, ok)
	}
}

func TestEffortCommandIsANote(t *testing.T) {
	row := func(content string) []byte {
		b, _ := json.Marshal(map[string]any{"type": "user", "uuid": "u1", "sessionId": "s", "timestamp": "2026-12-20T00:00:00Z", "message": map[string]any{"role": "user", "content": content}})
		return b
	}
	got, err := normalizeClaudeRow(row("<command-name>/effort</command-name>\n<command-message>effort</command-message>\n<command-args>medium</command-args>"), "s", 0)
	if err != nil || len(got) != 1 || got[0].Kind != KindTaskNotification || got[0].Status != "effort" || got[0].Content != "medium" {
		t.Fatalf("%+v %v", got, err)
	}
	out, _ := normalizeClaudeRow(row("<local-command-stdout>Set effort level to medium (saved as your default for new sessions)</local-command-stdout>"), "s", 0)
	if len(out) != 0 {
		t.Fatalf("stdout kept: %+v", out)
	}
}
