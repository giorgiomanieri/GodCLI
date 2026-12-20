package chat

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEffortSwitch(t *testing.T) {
	l := &live{effort: "medium"}
	if effortSwitch("claude", l, "medium") != "" || effortSwitch("claude", l, "") != "" || effortSwitch("claude", l, "huge") != "" {
		t.Fatal("switch without a new valid level")
	}
	if effortSwitch("codex", l, "high") != "" {
		t.Fatal("Codex switched")
	}
	if got := effortSwitch("claude", l, "high"); got != "/effort high" || l.effort != "high" {
		t.Fatalf("got %q, effort %q", got, l.effort)
	}
	if effortSwitch("claude", l, "high") != "" {
		t.Fatal("same level typed again")
	}
}

func TestKeepEffortDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	before := []byte("{\n  \"theme\": \"dark\",\n  \"modelSettings\": {\n    \"claude-opus-5-5\": {\n      \"autoCompactWindow\": 400000\n    }\n  }\n}\n")
	os.WriteFile(path, before, 0o644)
	go func() {
		time.Sleep(200 * time.Millisecond)
		os.WriteFile(path, []byte(`{"theme":"dark","modelSettings":{"claude-opus-5-5":{"autoCompactWindow":400000,"effortLevel":"high"}}}`), 0o644)
	}()
	keepEffortDefault(path, before, 2*time.Second)
	if got, _ := os.ReadFile(path); string(got) != string(before) {
		t.Fatalf("not restored: %s", got)
	}

	// Another change at the same time is left alone.
	other := []byte(`{"theme":"light","modelSettings":{"claude-sonnet-5-5":{"effortLevel":"high"}}}`)
	go func() {
		time.Sleep(200 * time.Millisecond)
		os.WriteFile(path, other, 0o644)
	}()
	keepEffortDefault(path, before, 2*time.Second)
	if got, _ := os.ReadFile(path); string(got) != string(other) {
		t.Fatalf("overwrote another change: %s", got)
	}
}
