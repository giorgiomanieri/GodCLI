// Package gitcli runs the git command line: arguments in an array (never a
// shell), no prompts, a hidden window on Windows, a timeout and bounded output.
package gitcli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ErrMissing: git is not installed (not in PATH).
var ErrMissing = errors.New("git is not installed")

// Error is git ending with a non-zero exit; Message is its own text, with
// credentials removed.
type Error struct {
	Code    int
	Message string
}

func (e *Error) Error() string { return e.Message }

// Result is what git printed and how it ended.
type Result struct {
	Stdout    []byte
	Stderr    string
	Code      int
	Truncated bool
}

// Opts tune one run.
type Opts struct {
	Stdin   []byte
	Timeout time.Duration // 30 s when zero
	Limit   int           // bytes of stdout kept, 8 MiB when zero
	// Globs lets pathspecs be patterns (check-ignore refuses literal ones).
	Globs bool
}

// Git is the git program found in PATH.
type Git struct{ path string }

// Find looks git up in PATH; a Git without it answers ErrMissing.
func Find() *Git {
	p, err := exec.LookPath("git")
	if err != nil {
		return &Git{}
	}
	return &Git{path: p}
}

// At uses the given program (tests).
func At(path string) *Git { return &Git{path: path} }

// Available reports whether git was found.
func (g *Git) Available() bool { return g != nil && g.path != "" }

// What every run gets: no terminal or window prompts, no editor, no pager,
// no optional locks; literal pathspecs unless Opts.Globs.
var quietEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GCM_INTERACTIVE=never",
	"SSH_ASKPASS_REQUIRE=never",
	"GIT_EDITOR=true",
	"GIT_SEQUENCE_EDITOR=true",
	"GIT_MERGE_AUTOEDIT=no",
	"GIT_PAGER=cat",
	"GIT_OPTIONAL_LOCKS=0",
}

// What a repository's own config (.git/config) may not decide, since it would
// run a program: the file-system monitor, the hooks (a folder with none), the
// ext:: transport. core.sshCommand is set by safeArgs.
var safeConfig = []string{"-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never"}

var (
	noHooksOnce sync.Once
	noHooksPath string
)

// noHooks is an empty folder of GodCLI's own: git finds no hook there.
func noHooks() string {
	noHooksOnce.Do(func() {
		if d, err := os.MkdirTemp("", "godcli-no-hooks-"); err == nil {
			noHooksPath = d
			return
		}
		// A folder that does not exist has no hooks either.
		noHooksPath = filepath.Join(os.TempDir(), "godcli-no-hooks-missing", "none")
	})
	return filepath.ToSlash(noHooksPath)
}

// network reports whether a git command may connect to a remote (and so start ssh).
func network(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "fetch", "pull", "push", "ls-remote", "clone", "submodule":
		return true
	}
	return false
}

// userSSH is the ssh command the user chose for every repository: their
// global or system git config, else GIT_SSH, else plain ssh. The
// repository's own config is never read for it. GIT_SSH_COMMAND, when set,
// still wins over all of these, as git always does.
func (g *Git) userSSH(ctx context.Context, dir string) string {
	for _, scope := range []string{"--global", "--system"} {
		cmd := exec.CommandContext(ctx, g.path, "config", scope, "--get", "core.sshCommand")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), quietEnv...)
		HideWindow(cmd)
		if out, err := cmd.Output(); err == nil {
			if s := strings.TrimSpace(string(out)); s != "" {
				return s
			}
		}
	}
	if p := os.Getenv("GIT_SSH"); p != "" && !strings.ContainsAny(p, "\"\r\n") {
		return `"` + filepath.ToSlash(p) + `"`
	}
	return "ssh"
}

// safeArgs are the -c options every run starts with.
func (g *Git) safeArgs(ctx context.Context, dir string, args []string) []string {
	out := append([]string{"-c", "core.quotepath=off", "-c", "color.ui=never", "-c", "core.hooksPath=" + noHooks()}, safeConfig...)
	ssh := ""
	if network(args) {
		ssh = g.userSSH(ctx, dir)
	}
	return append(out, "-c", "core.sshCommand="+ssh)
}

// Run runs git in dir with args. A non-zero exit is returned in Result.Code,
// not as an error; err is for git missing, a timeout or a failed start.
func (g *Git) Run(ctx context.Context, dir string, o Opts, args ...string) (Result, error) {
	if !g.Available() {
		return Result{}, ErrMissing
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	limit := o.Limit
	if limit <= 0 {
		limit = 8 << 20
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	full := append(append(g.safeArgs(ctx, dir, args), "--no-pager"), args...)
	cmd := exec.CommandContext(ctx, g.path, full...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), quietEnv...)
	if !o.Globs {
		cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	}
	cmd.WaitDelay = 2 * time.Second
	HideWindow(cmd)
	if o.Stdin != nil {
		cmd.Stdin = bytes.NewReader(o.Stdin)
	}
	out := &capped{max: limit}
	errOut := &capped{max: 64 << 10}
	cmd.Stdout = out
	cmd.Stderr = errOut
	err := cmd.Run()
	res := Result{Stdout: out.buf.Bytes(), Stderr: errOut.buf.String(), Truncated: out.over}
	if ctx.Err() == context.DeadlineExceeded {
		return res, &Error{Code: -1, Message: "git did not finish in time (" + timeout.String() + ")"}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		res.Code = exit.ExitCode()
		return res, nil
	}
	return res, err
}

// Must runs git and turns a non-zero exit into an *Error with git's message.
func (g *Git) Must(ctx context.Context, dir string, o Opts, args ...string) (Result, error) {
	res, err := g.Run(ctx, dir, o, args...)
	if err != nil {
		return res, err
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(string(res.Stdout))
		}
		if msg == "" {
			msg = "git " + args[0] + " failed"
		}
		return res, &Error{Code: res.Code, Message: Clean(msg)}
	}
	return res, nil
}

type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.max - c.buf.Len()
	if room <= 0 {
		c.over = c.over || len(p) > 0
		return len(p), nil
	}
	if len(p) > room {
		c.buf.Write(p[:room])
		c.over = true
		return len(p), nil
	}
	return c.buf.Write(p)
}

var (
	urlCreds = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s@]+@`)
	tokens   = regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,})`)
)

// Clean removes credentials (user:token@ in addresses, known token shapes)
// from git's text and keeps at most 4000 characters.
func Clean(s string) string {
	s = urlCreds.ReplaceAllString(s, "${1}***@")
	s = tokens.ReplaceAllString(s, "***")
	if len(s) > 4000 {
		s = s[:4000] + "…"
	}
	return s
}
