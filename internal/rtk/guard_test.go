package rtk

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheHookGivesUpBeforeClaudeRefusesTheCommand(t *testing.T) {
	if out, ended := within(time.Minute, func(w io.Writer) { io.WriteString(w, "{}") }); !ended || string(out) != "{}" {
		t.Fatalf("%q %v", out, ended)
	}
	// Stuck: nothing is printed, so the command runs as it is.
	stuck := make(chan struct{})
	defer close(stuck)
	out, ended := within(20*time.Millisecond, func(w io.Writer) { io.WriteString(w, "half"); <-stuck })
	if ended || out != nil {
		t.Fatalf("%q %v", out, ended)
	}
	if hookLimit >= Timeout*time.Second {
		t.Fatal("Claude Code would refuse the command first")
	}
}

func TestOnlySlowHooksAreNoted(t *testing.T) {
	dir := t.TempDir()
	main := time.Now()
	noteSlow(dir, main.Add(-time.Second), main, main.Add(time.Second), true)
	if _, err := os.Stat(filepath.Join(dir, slowLog)); err == nil {
		t.Fatal("a quick one was noted")
	}
	noteSlow(dir, main.Add(-20*time.Second), main, main.Add(8*time.Second), false)
	b, _ := os.ReadFile(filepath.Join(dir, slowLog))
	if !strings.Contains(string(b), "total=28.0s start=20.0s hook=8.0s ended=false") {
		t.Fatalf("%q", b)
	}
}
