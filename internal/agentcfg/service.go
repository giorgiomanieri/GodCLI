package agentcfg

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Service is the agents block's server side.
type Service struct {
	DB   *sql.DB
	Dirs Dirs
	// ProjectKnown says whether a folder is a project GodCLI knows (the
	// catalog's): project settings are read and written only there.
	ProjectKnown func(ctx context.Context, path string) bool
	// HookSettings is the file GodCLI passes to claude --settings.
	HookSettings string
	// InUse says whether a session of the account in dir runs in GodCLI.
	InUse func(provider, dir string) bool
	// RunCLI runs an agent CLI with arguments (never through a shell) and
	// returns its output; replaced in tests.
	RunCLI func(ctx context.Context, provider string, env []string, args ...string) ([]byte, error)
	// Trash moves a folder to the Recycle Bin (deletes it off Windows); replaced in tests.
	Trash func(path string) error
}

// New returns a Service over the CLIs' default folders.
func New(db *sql.DB, dataDir string) *Service {
	return &Service{DB: db, Dirs: DefaultDirs(dataDir), RunCLI: runCLI, Trash: toTrash}
}

func (s *Service) trash(path string) error {
	if s.Trash != nil {
		return s.Trash(path)
	}
	return toTrash(path)
}

// runCLI runs claude or codex hidden, with a timeout, and with env added
// over GodCLI's own environment (a later value wins).
func runCLI(ctx context.Context, provider string, env []string, args ...string) ([]byte, error) {
	path, err := exec.LookPath(provider)
	if err != nil {
		return nil, errf(404, "CLI_MISSING", "%s is not installed or not on the PATH", provider)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), env...)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, errf(502, "CLI_FAILED", "%s: %s", provider, msg)
	}
	if len(out) > 8<<20 {
		out = out[:8<<20]
	}
	return out, nil
}
