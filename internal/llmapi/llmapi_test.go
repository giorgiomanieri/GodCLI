package llmapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/ollama"
)

func TestStoreKeepsKeysPrivate(t *testing.T) {
	Init(t.TempDir())
	name, base, key := "DeepSeek", "https://api.deepseek.com/", "sk-test"
	if _, err := Save("deepseek", Change{Name: &name, BaseURL: &base, Key: &key}); err != nil {
		t.Fatal(err)
	}
	pub, _ := PublicList()
	if len(pub) != 1 || !pub[0].HasKey || pub[0].BaseURL != "https://api.deepseek.com" {
		t.Fatalf("%+v", pub)
	}
	raw, _ := json.Marshal(pub)
	if strings.Contains(string(raw), key) {
		t.Fatal("key in the public list")
	}
	// A save without key keeps it.
	ms := []string{" deepseek-chat ", "deepseek-chat", ""}
	if e, _ := Save("deepseek", Change{Models: &ms}); e.Key != key || len(e.Models) != 1 {
		t.Fatalf("%+v", e)
	}
	bad := "ftp://x"
	if _, err := Save("deepseek", Change{BaseURL: &bad}); err == nil {
		t.Fatal("ftp accepted")
	}
	if _, err := Save("Bad ID", Change{BaseURL: &base}); err == nil {
		t.Fatal("bad id accepted")
	}
	if _, err := Resolve("deepseek/deepseek-chat"); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve("nope/x"); err == nil {
		t.Fatal("unknown endpoint resolved")
	}
}

// TestLoopOverAPI: the agent loop on a fake OpenAI-compatible server, with a tool call
// and DeepSeek-style reasoning sent back within the turn.
func TestLoopOverAPI(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("42\n"), 0o644)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer sk-test" {
			http.Error(w, `{"error":{"message":"bad"}}`, 401)
			return
		}
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		calls++
		if calls == 1 {
			w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"reasoning_content":"devo leggere","tool_calls":[{"id":"call_x","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"notes.txt\"}"}}]}}]}`))
			return
		}
		asst, tool := req.Messages[len(req.Messages)-2], req.Messages[len(req.Messages)-1]
		if asst["reasoning_content"] != "devo leggere" || tool["tool_call_id"] != "call_x" || !strings.Contains(tool["content"].(string), "42") {
			t.Errorf("sent back %v / %v", asst, tool)
		}
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"È 42."}}]}`))
	}))
	defer srv.Close()
	Init(t.TempDir())
	base, key := srv.URL, "sk-test"
	Save("fake", Change{BaseURL: &base, Key: &key})
	b, err := Resolve("fake/m1")
	if err != nil {
		t.Fatal(err)
	}
	ans, hist, err := ollama.Run(t.Context(), ollama.Options{Dir: dir, Backend: b, Task: "che numero?"})
	if err != nil || ans != "È 42." {
		t.Fatalf("%q %v", ans, err)
	}
	// A new turn does not send the old reasoning again.
	for _, m := range toAPI(append(hist, ollama.Message{Role: "user", Content: "ancora"})) {
		if m.ReasoningContent != "" {
			t.Fatal("old reasoning sent again")
		}
	}
}

// TestStreamedToolCall: tool call arguments arrive in pieces over SSE.
func TestStreamedToolCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []string{
			`{"choices":[{"delta":{"reasoning_content":"pen"}}]}`,
			`{"choices":[{"delta":{"reasoning_content":"so"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read_file","arguments":"{\"pa"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a\"}"}}]}}]}`,
		} {
			w.Write([]byte("data: " + c + "\n\n"))
		}
		w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	Init(t.TempDir())
	base, key := srv.URL, "k"
	Save("s", Change{BaseURL: &base, Key: &key})
	b, _ := Resolve("s/m")
	m, err := b.Next(t.Context(), []Message{{Role: "user", Content: "x"}}, nil)
	if err != nil || m.Thinking != "penso" || len(m.ToolCalls) != 1 || m.ToolCalls[0].ID != "c1" || string(m.ToolCalls[0].Function.Arguments) != `{"path":"a"}` {
		t.Fatalf("%+v %v", m, err)
	}
}
