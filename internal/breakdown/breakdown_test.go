package breakdown

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFile(t *testing.T) {
	big := strings.Repeat("x", 4000)
	lines := []string{
		`{"type":"user","message":{"content":"ciao"}}`,
		`{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":3},"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"` + big + `"}]}}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"fatto"}]}}`,
		// A call a script made by itself: not the model's, and it never read it.
		`{"type":"assistant","isVirtual":true,"message":{"id":"v1","content":[{"type":"tool_use","id":"t2","name":"Write","input":{"content":"` + big + `"}}]}}`,
		`{"type":"user","isVirtual":true,"message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"` + big + `"}]}}`,
		`{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"ok"}]}}`,
	}
	p := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0o600)
	r, err := File(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.Turns != 3 || r.Input != 10 || r.CacheRead != 5 || r.Output != 3 {
		t.Fatalf("%+v", r)
	}
	if r.Sources[0].ID != "commands" || r.Sources[0].Tokens != 1000 || r.Sources[0].Reread != 2000 {
		t.Fatalf("%+v", r.Sources)
	}
}
