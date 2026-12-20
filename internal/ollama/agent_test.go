package ollama

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/localagent"
)

func TestInsideRefusesEscapes(t *testing.T) {
	dir := t.TempDir()
	if _, err := inside(dir, "a/b.txt"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"..", "../x", filepath.Join(dir, "..", "y")} {
		if _, err := inside(dir, p); err == nil {
			t.Fatalf("%s accepted", p)
		}
	}
}

func TestBuiltinTools(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nfunc Hello() {}\n"), 0o644)
	ro := builtinTools(dir, false)
	if _, ok := ro["write_file"]; ok {
		t.Fatal("read-only has write_file")
	}
	if _, ok := ro["run_command"]; ok {
		t.Fatal("read-only has run_command")
	}
	out, isErr := ro["search_files"].run(t.Context(), json.RawMessage(`{"pattern":"func Hello"}`))
	if isErr || !strings.Contains(out, "a.go:2:") {
		t.Fatalf("search: %q", out)
	}
	rw := builtinTools(dir, true)
	if _, isErr := rw["edit_file"].run(t.Context(), json.RawMessage(`{"path":"a.go","old":"Hello","new":"Ciao"}`)); isErr {
		t.Fatal("edit failed")
	}
	if out, _ := rw["read_file"].run(t.Context(), json.RawMessage(`{"path":"a.go"}`)); !strings.Contains(out, "2\tfunc Ciao() {}") {
		t.Fatalf("read: %q", out)
	}
	if _, isErr := rw["write_file"].run(t.Context(), json.RawMessage(`{"path":"../out.txt","content":"x"}`)); !isErr {
		t.Fatal("wrote outside the folder")
	}
}

// TestRunLoop: the model asks for a tool, gets its result, then answers.
func TestRunLoop(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("la risposta è 42\n"), 0o644)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			w.Write([]byte(`{"model_info":{"qwen3.context_length":40960},"capabilities":["completion","tools"]}`))
		case "/api/chat":
			var req struct {
				Messages []Message        `json:"messages"`
				Tools    []map[string]any `json:"tools"`
				Options  map[string]any   `json:"options"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			if calls.Add(1) == 1 {
				if len(req.Tools) < 3 || req.Options["num_ctx"].(float64) != 32768 || req.Messages[0].Role != "system" {
					t.Errorf("first request: %d tools, %v", len(req.Tools), req.Options)
				}
				w.Write([]byte(`{"message":{"role":"assistant","content":"","thinking":"leggo","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"notes.txt"}}}]}}`))
				return
			}
			last := req.Messages[len(req.Messages)-1]
			if last.Role != "tool" || !strings.Contains(last.Content, "42") {
				t.Errorf("tool result not sent back: %+v", last)
			}
			w.Write([]byte(`{"message":{"role":"assistant","content":"È 42."}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("OLLAMA_HOST", srv.URL)
	var kinds []string
	ans, hist, err := Run(t.Context(), Options{Dir: dir, Model: "qwen3:8b", Task: "Che numero c'è in notes.txt?",
		Emit: func(e localagent.Event) { kinds = append(kinds, e.Type) }})
	if err != nil || ans != "È 42." {
		t.Fatalf("answer %q, %v", ans, err)
	}
	if got := strings.Join(kinds, ","); got != "thinking,tool_call,tool_result,text,final" {
		t.Fatalf("events %s", got)
	}
	// system, user, assistant (tool call), tool, assistant
	if len(hist) != 5 || hist[3].Role != "tool" {
		t.Fatalf("history %+v", hist)
	}
}
