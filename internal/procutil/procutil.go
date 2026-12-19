// Package procutil starts the external programs of the providers block safely:
// argument arrays (never a shell of the user's choosing), a hidden window on
// Windows, the whole process tree ended when they are stopped.
package procutil

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Command is exec.CommandContext with the window hidden and, for a Windows
// .cmd/.bat shim (how npm installs CLIs), each argument escaped for cmd.exe so
// that no character of it can act as a command (as cross-spawn does).
func Command(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	if runtime.GOOS == "windows" && IsShim(path) {
		setShimCmdLine(cmd, path, args)
	}
	hide(cmd)
	cmd.Cancel = func() error { return KillTree(cmd) }
	return cmd
}

// IsShim reports a Windows batch file (.cmd or .bat).
func IsShim(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".cmd" || ext == ".bat"
}

// FlattenForShim makes a prompt one line: cmd.exe cuts an argument at its first newline.
func FlattenForShim(s string) string {
	return strings.TrimSpace(newlines.ReplaceAllString(s, " "))
}

var newlines = regexp.MustCompile(`\s*\r?\n\s*`)

var (
	quoteRun    = regexp.MustCompile(`(\\*)"`)
	trailingBS  = regexp.MustCompile(`(\\*)$`)
	cmdMetaChar = regexp.MustCompile("([()\\]\\[%!^\"`<>&|;, *?])")
)

// escapeArg quotes one argument for CreateProcess and then escapes every cmd.exe
// metacharacter with ^; double escapes again, for a shim that passes %* on.
func escapeArg(arg string, double bool) string {
	arg = quoteRun.ReplaceAllString(arg, `$1$1\"`)
	arg = trailingBS.ReplaceAllString(arg, `$1$1`)
	arg = `"` + arg + `"`
	arg = cmdMetaChar.ReplaceAllString(arg, "^$1")
	if double {
		arg = cmdMetaChar.ReplaceAllString(arg, "^$1")
	}
	return arg
}

// shimCommandLine is the cmd.exe command line that runs a shim with args.
func shimCommandLine(path string, args []string) string {
	parts := []string{escapeArg(path, false)}
	for _, a := range args {
		parts = append(parts, escapeArg(a, true))
	}
	return `/d /s /c "` + strings.Join(parts, " ") + `"`
}
