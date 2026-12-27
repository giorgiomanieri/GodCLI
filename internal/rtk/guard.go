package rtk

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Claude Code refuses a command whose PreToolUse hook does not end in time, while rtk only makes
// its output shorter: the hook gives up by itself long before, and the command runs as it is.
const (
	hookLimit = 8 * time.Second
	// Timeout is what Claude Code gives the hook, in seconds. It is long because on a computer
	// under load the shell and GodCLI may take tens of seconds just to start.
	Timeout = 120

	slowHook   = 5 * time.Second
	slowLog    = "rtk-slow.log"
	slowLogMax = 256 << 10
)

// within runs f and gives what it wrote, or false when it did not end in time.
func within(limit time.Duration, f func(io.Writer)) ([]byte, bool) {
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		f(&out)
	}()
	select {
	case <-done:
		return out.Bytes(), true
	case <-time.After(limit):
		return nil, false
	}
}

// noteSlow keeps the times of a slow hook in GodCLI's data folder, never the command: begun is
// when its shell started, main when GodCLI's own code did.
func noteSlow(dataDir string, begun, main, end time.Time, ended bool) {
	if dataDir == "" || end.Sub(begun) < slowHook {
		return
	}
	path := filepath.Join(dataDir, slowLog)
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() > slowLogMax {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s total=%.1fs start=%.1fs hook=%.1fs ended=%t\n", end.Format(time.RFC3339), end.Sub(begun).Seconds(), main.Sub(begun).Seconds(), end.Sub(main).Seconds(), ended)
}
