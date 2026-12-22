package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
)

const maxLog = 1 << 20

// openLog keeps what GodCLI says, and what it crashes with, in <dataDir>/godcli.log: the
// Windows program has no console, so a version that did not start left no reason behind.
func openLog(dataDir string) {
	path := filepath.Join(dataDir, "godcli.log")
	if info, err := os.Stat(path); err == nil && info.Size() > maxLog {
		_ = os.Rename(path, path+".old")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	// The file first: without a console, writing to stderr fails and would stop the copy.
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(f, os.Stderr), nil)))
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	slog.Info("godcli starting", "version", version, "pid", os.Getpid(), "afterUpdate", justUpdated)
}
