package buildcheck

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func goProject(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/p\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDecide(t *testing.T) {
	data := t.TempDir()
	proj := goProject(t, "package p\n\nfunc F() int { return 1 }\n")
	ctx := context.Background()
	in := hookInput{SessionID: "s1", Cwd: proj}
	if !Enabled(data) || Enabled("") {
		t.Fatal("on by default, off without a data folder")
	}
	// Off: nothing runs.
	if err := SetEnabled(data, false); err != nil {
		t.Fatal(err)
	}
	if out := Decide(ctx, data, in); out != "" {
		t.Fatalf("off: %q", out)
	}
	if err := SetEnabled(data, true); err != nil {
		t.Fatal(err)
	}
	if r := Rules(data, proj); !strings.Contains(r, "go build ./...") {
		t.Fatalf("rules %q", r)
	}
	if out := Decide(ctx, data, in); out != "" {
		t.Fatalf("good build blocked: %q", out)
	}
	// A broken file keeps the turn going, with the error.
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(proj, "p.go"), []byte("package p\n\nfunc F() int { return \"x\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := Decide(ctx, data, in)
	var d map[string]string
	if json.Unmarshal([]byte(out), &d) != nil || d["decision"] != "block" || !strings.Contains(d["reason"], "p.go") {
		t.Fatalf("broken build: %q", out)
	}
	// Never more than maxBlocks times in a row.
	in.StopHookActive = true
	n := 1
	for Decide(ctx, data, in) != "" {
		if n++; n > maxBlocks+1 {
			t.Fatal("blocks forever")
		}
	}
	if n != maxBlocks {
		t.Fatalf("blocked %d times", n)
	}
	// Off again: the folder has no rules.
	_ = SetEnabled(data, false)
	if Rules(data, proj) != "" {
		t.Fatal("rules while off")
	}
}

func TestDetectNothing(t *testing.T) {
	if c := Detect(t.TempDir()); len(c) != 0 {
		t.Fatalf("%v", c)
	}
}
