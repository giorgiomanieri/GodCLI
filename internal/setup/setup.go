// Package setup makes a new Windows computer ready for the agents with nothing for the person to
// do: at GodCLI's start it installs, in the background and for this user only (no administrator
// rights), what Claude Code and Codex need and is missing: Git for Windows, whose Bash Claude's
// Code Mode runs on, Claude Code and Codex, each from its maker's own installer. A tool seen here
// once is never installed again: who removed it did not want it.
package setup

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/envpath"
)

// The states of a tool.
const (
	Waiting    = "waiting"
	Installing = "installing"
	Done       = "done"
	Failed     = "failed"
)

// Item is a tool that was missing.
type Item struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// Status is what the interface shows; no items when nothing was missing.
type Status struct {
	Running bool   `json:"running"`
	Items   []Item `json:"items"`
}

type tool struct {
	id, name, script string
	found            func() bool
}

// Service installs what is missing.
type Service struct {
	// OnChange is called after each change of the status.
	OnChange func()

	dataDir string
	tools   []tool
	// run executes one of the scripts; waits are the pauses before each new try (both replaced in tests).
	run   func(ctx context.Context, script string) error
	waits []time.Duration
	again chan struct{}

	mu     sync.Mutex
	status Status
}

// New returns the service; gitFound reports whether Claude Code finds Git for Windows' Bash.
func New(dataDir string, gitFound func() bool) *Service {
	onPath := func(name string) func() bool {
		return func() bool { _, err := exec.LookPath(name); return err == nil }
	}
	return &Service{dataDir: dataDir, run: powerShell, again: make(chan struct{}, 1),
		waits: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute},
		// Git first: a Claude session started without it has no Code Mode until it starts again.
		tools: []tool{
			{"git", "Git", GitScript, gitFound},
			{"claude", "Claude Code", ClaudeScript, onPath("claude")},
			{"codex", "Codex", CodexScript, onPath("codex")},
		}}
}

// Status returns a copy of the status.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{Running: s.status.Running, Items: append([]Item{}, s.status.Items...)}
}

// Retry tries again at once what failed.
func (s *Service) Retry() {
	select {
	case s.again <- struct{}{}:
	default:
	}
}

func (s *Service) change(f func(*Status)) {
	s.mu.Lock()
	f(&s.status)
	s.mu.Unlock()
	if s.OnChange != nil {
		s.OnChange()
	}
}

func (s *Service) set(id, state, problem string) {
	s.change(func(st *Status) {
		for i := range st.Items {
			if st.Items[i].ID == id {
				st.Items[i].State, st.Items[i].Error = state, problem
			}
		}
	})
}

// Run installs what is missing, and tries again what failed, until all is there or ctx ends.
func (s *Service) Run(ctx context.Context) {
	envpath.Refresh()
	seen := s.seen()
	var missing []tool
	for _, t := range s.tools {
		switch {
		case t.found():
			seen = s.remember(seen, t.id)
		case !slices.Contains(seen, t.id):
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		return
	}
	s.change(func(st *Status) {
		for _, t := range missing {
			st.Items = append(st.Items, Item{ID: t.id, Name: t.name, State: Waiting})
		}
	})
	for try := 0; ; try++ {
		s.change(func(st *Status) { st.Running = true })
		var failed []tool
		for _, t := range missing {
			s.set(t.id, Installing, "")
			slog.Info("setup: installing", "tool", t.id)
			err := s.install(ctx, t)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				slog.Warn("setup: not installed", "tool", t.id, "error", err)
				s.set(t.id, Failed, clip(err.Error(), 300))
				failed = append(failed, t)
				continue
			}
			slog.Info("setup: installed", "tool", t.id)
			seen = s.remember(seen, t.id)
			s.set(t.id, Done, "")
		}
		s.change(func(st *Status) { st.Running = false })
		if missing = failed; len(missing) == 0 {
			return
		}
		// The network may come later; after the last pause only the person's "Try again" counts.
		var later <-chan time.Time
		if try < len(s.waits) {
			later = time.After(s.waits[try])
		}
		select {
		case <-ctx.Done():
			return
		case <-s.again:
		case <-later:
		}
	}
}

func (s *Service) install(ctx context.Context, t tool) error {
	// Installed by hand in the meantime.
	if envpath.Refresh(); t.found() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	script := t.script
	// GODCLI_SETUP_SCRIPTS, a folder of <tool>.ps1, stands for the real installers in a trial.
	if dir := os.Getenv("GODCLI_SETUP_SCRIPTS"); dir != "" {
		b, err := os.ReadFile(filepath.Join(dir, t.id+".ps1"))
		if err != nil {
			return err
		}
		script = string(b)
	}
	if err := s.run(ctx, script); err != nil {
		return err
	}
	if envpath.Refresh(); !t.found() {
		return errors.New("the installer ended, but " + t.name + " is not there")
	}
	return nil
}

func (s *Service) file() string { return filepath.Join(s.dataDir, "setup.json") }

// seen are the tools this computer had once.
func (s *Service) seen() []string {
	var v struct{ Seen []string }
	b, _ := os.ReadFile(s.file())
	_ = json.Unmarshal(b, &v)
	return v.Seen
}

func (s *Service) remember(seen []string, id string) []string {
	if slices.Contains(seen, id) {
		return seen
	}
	seen = append(seen, id)
	b, _ := json.Marshal(map[string][]string{"seen": seen})
	if err := os.WriteFile(s.file(), b, 0o600); err != nil {
		slog.Warn("setup: not remembered", "error", err)
	}
	return seen
}

// powerShell runs a script in a hidden Windows PowerShell; its error is what it said last.
func powerShell(ctx context.Context, script string) error {
	ps, err := exec.LookPath("powershell")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	// PowerShell 7's modules, inherited from a terminal, break Windows PowerShell's own.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(strings.ToUpper(v), "PSMODULEPATH=") })
	cmd.WaitDelay = 5 * time.Second
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	text := strings.TrimSpace(string(out))
	slog.Warn("setup: installer output", "output", clip(text, 4000))
	if text == "" {
		return err
	}
	return errors.New(text)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
