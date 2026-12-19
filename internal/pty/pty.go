// Package pty runs a program in a pseudo terminal and fans its output out to
// several readers.
//
// On Windows the terminal is a ConPTY (Windows 10 1809 or later). Other
// platforms get a stub whose Start returns ErrUnsupported until a Unix
// implementation is written.
//
// Hub keeps a bounded scrollback ring of the terminal's output, so a device that
// connects late still sees the recent screen, and delivers each chunk to any
// number of subscribers without letting a slow one stall the terminal.
package pty

import (
	"errors"
	"os"
	"strings"
)

// Default terminal size, the one CodeCLI gives a terminal whose client did not
// report its own.
const (
	DefaultCols uint16 = 80
	DefaultRows uint16 = 24
)

// ErrUnsupported is returned by Start on platforms without an implementation.
var ErrUnsupported = errors.New("pty: not supported on this platform")

// ErrClosed is returned by methods called after Close.
var ErrClosed = errors.New("pty: terminal closed")

// Options describes the program to start and the terminal it runs in.
type Options struct {
	// Command is the program to run. A bare name is looked up in PATH.
	Command string
	// Args are the program's arguments, without the program itself.
	Args []string
	// Dir is the working directory; empty means the current one.
	Dir string
	// Env is the environment as "KEY=value" entries. Nil means the current
	// process environment. See TerminalEnv for the variables added to it.
	Env []string
	// Cols and Rows are the terminal size in cells; zero means DefaultCols or
	// DefaultRows.
	Cols, Rows uint16
}

// terminalDefaults are the variables CodeCLI sets for every program it runs in
// a terminal, so CLIs draw with full colour.
var terminalDefaults = [...][2]string{
	{"TERM", "xterm-256color"},
	{"COLORTERM", "truecolor"},
	{"FORCE_COLOR", "3"},
}

// TerminalEnv returns the environment a program started with env gets.
//
// With a nil env it is the current process environment with TERM,
// COLORTERM and FORCE_COLOR set to xterm-256color, truecolor and 3, replacing
// inherited values as CodeCLI does. With a non-nil env those variables are
// only added when env lacks them, so a caller's explicit choice wins.
// Keys are compared without regard to case on Windows.
func TerminalEnv(env []string) []string {
	override := env == nil
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+len(terminalDefaults))
	for _, kv := range env {
		if override && isDefaultKey(envKey(kv)) {
			continue
		}
		out = append(out, kv)
	}
	for _, d := range terminalDefaults {
		if !override && hasKey(out, d[0]) {
			continue
		}
		out = append(out, d[0]+"="+d[1])
	}
	return out
}

func isDefaultKey(k string) bool {
	for _, d := range terminalDefaults {
		if keyEqual(k, d[0]) {
			return true
		}
	}
	return false
}

func hasKey(env []string, key string) bool {
	for _, kv := range env {
		if keyEqual(envKey(kv), key) {
			return true
		}
	}
	return false
}

// envKey returns the part of kv before '='. Windows keeps per-drive variables
// such as "=C:=C:\\x", whose name starts with '='; the first '=' is skipped.
func envKey(kv string) string {
	if i := strings.IndexByte(kv[min(1, len(kv)):], '='); i >= 0 {
		return kv[:i+min(1, len(kv))]
	}
	return kv
}

func size(cols, rows uint16) (uint16, uint16) {
	if cols == 0 {
		cols = DefaultCols
	}
	if rows == 0 {
		rows = DefaultRows
	}
	return cols, rows
}
