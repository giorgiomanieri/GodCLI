package procutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestEscapeArgNeutralizesMetaChars(t *testing.T) {
	got := escapeArg(`a & del x | "q" %PATH%`, false)
	for _, c := range []string{"&", "|", "%", "\""} {
		if strings.Count(got, c) != strings.Count(got, "^"+c) {
			t.Fatalf("%q left unescaped in %s", c, got)
		}
	}
	if !strings.HasPrefix(escapeArg("x", true), "^^^\"") {
		t.Fatalf("double escape: %s", escapeArg("x", true))
	}
	if got := escapeArg(`C:\dir\`, false); !strings.Contains(got, `dir\\`) {
		t.Fatalf("trailing backslashes doubled before the quote: %s", got)
	}
}

func TestFlattenForShim(t *testing.T) {
	if got := FlattenForShim("one\r\n  two\nthree  "); got != "one two three" {
		t.Fatalf("%q", got)
	}
}

func TestShimArgumentsArriveIntact(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd shims are Windows only")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out.txt")
	shim := filepath.Join(dir, "echo args.cmd")
	// The shim passes its arguments on to the test binary, as npm shims pass them to node.
	exe, _ := os.Executable()
	body := "@echo off\r\n\"" + exe + "\" -test.run=TestHelperWriteArgs -- %*\r\n"
	if err := os.WriteFile(shim, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	args := []string{`hello & echo pwned > ` + filepath.Join(dir, "pwned.txt"), `quote " and %OS% and ^caret (paren) !bang!`}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := Command(ctx, shim, args...)
	cmd.Env = append(os.Environ(), "PROCUTIL_HELPER_OUT="+out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned.txt")); err == nil {
		t.Fatal("an argument ran as a command")
	}
	got, _ := os.ReadFile(out)
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || lines[0] != args[0] {
		t.Fatalf("args arrived as %q", lines)
	}
	if !strings.Contains(lines[1], `quote " and`) || !strings.Contains(lines[1], "(paren)") {
		t.Fatalf("second arg %q", lines[1])
	}
}

func TestHelperWriteArgs(t *testing.T) {
	out := os.Getenv("PROCUTIL_HELPER_OUT")
	if out == "" {
		t.Skip("helper")
	}
	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
		}
	}
	os.WriteFile(out, []byte(strings.Join(args, "\n")), 0o600)
}

func TestKillTreeStopsTheProgram(t *testing.T) {
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "-test.run=TestHelperSleep")
	cmd.Env = append(os.Environ(), "PROCUTIL_SLEEP=1")
	hide(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if err := KillTree(cmd); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
	}
}

func TestHelperSleep(t *testing.T) {
	if os.Getenv("PROCUTIL_SLEEP") == "" {
		t.Skip("helper")
	}
	time.Sleep(time.Minute)
}
