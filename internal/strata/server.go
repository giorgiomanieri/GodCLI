package strata

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/localagent"
)

// Profile is a saved model configuration.
type Profile = localagent.Profile

// ServerState is what the settings show of the local Strata server.
type ServerState struct {
	Installed bool      `json:"installed"`
	Running   bool      `json:"running"`
	Model     string    `json:"model,omitempty"`
	URL       string    `json:"url"`
	Profiles  []Profile `json:"profiles"`
	// Busy is the action under way ("start" or "stop"), Error how the last one ended.
	Busy  string `json:"busy,omitempty"`
	Error string `json:"error,omitempty"`
}

var (
	opMu    sync.Mutex
	opBusy  string
	opError string
)

func strataRoot() string { return localagent.StrataRoot() }

func strataCmd() string {
	p := filepath.Join(strataRoot(), "terminal", "current", "bin", "strata.cmd")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

func profiles() []Profile { return localagent.Profiles() }

// State reads the server and the saved configurations.
func State(ctx context.Context) ServerState {
	url, _, model, _, err := agentcfg.StrataLocal(ctx)
	st := ServerState{Installed: strataCmd() != "", Running: err == nil, Model: model, URL: url, Profiles: profiles()}
	for i := range st.Profiles {
		st.Profiles[i].Active = st.Running && st.Profiles[i].Model != "" && st.Profiles[i].Model == model
	}
	opMu.Lock()
	st.Busy, st.Error = opBusy, opError
	opMu.Unlock()
	return st
}

// ErrBusy says another start or stop is under way.
var ErrBusy = errors.New("the Strata server is already starting or stopping")

// Control starts the profile (stopping the one that serves first) or stops the server.
// It returns at once; State says when it is done.
func Control(action, profile string) error {
	cmdPath := strataCmd()
	if cmdPath == "" {
		return errors.New("Strata is not installed")
	}
	if action != "start" && action != "stop" {
		return errors.New("unknown action")
	}
	known := map[string]bool{}
	for _, p := range profiles() {
		known[p.ID] = true
	}
	if action == "start" && !known[profile] {
		return errors.New("unknown model configuration")
	}
	opMu.Lock()
	if opBusy != "" {
		opMu.Unlock()
		return ErrBusy
	}
	opBusy, opError = action, ""
	opMu.Unlock()
	go func() {
		err := run(cmdPath, action, profile)
		opMu.Lock()
		opBusy = ""
		if err != nil {
			opError = err.Error()
		}
		opMu.Unlock()
	}()
	return nil
}

func run(cmdPath, action, profile string) error {
	strataRun := func(timeout time.Duration, args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		c := exec.CommandContext(ctx, "cmd", append([]string{"/c", cmdPath}, args...)...)
		gitcli.HideWindow(c)
		c.Dir = strataRoot()
		out, err := c.CombinedOutput()
		if err != nil {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			return errors.New(strings.TrimSpace(lines[len(lines)-1]))
		}
		return nil
	}
	// Stop whatever serves now: the launch profiles of the saved configurations.
	var firstErr error
	for _, p := range State(context.Background()).Profiles {
		if p.Active || action == "stop" {
			if err := strataRun(2*time.Minute, "runtime", "stop", "--profile", "launch-"+p.ID, "--wait", "60"); err != nil && firstErr == nil && p.Active {
				firstErr = err
			}
		}
	}
	if action == "stop" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, _, _, _, err := agentcfg.StrataLocal(ctx); err == nil {
			if firstErr != nil {
				return firstErr
			}
			return errors.New("the server is still answering: it may have been started outside GodCLI")
		}
		return nil
	}
	return strataRun(10*time.Minute, "runtime", "start", "--profile", "launch-"+profile)
}

// EnsureProfile makes the server serve the configuration id, starting it (and stopping the one that
// serves) when another is loaded; it waits until the server answers with it, at most wait.
func EnsureProfile(ctx context.Context, id string, wait time.Duration) error {
	active := func() (bool, ServerState) {
		st := State(ctx)
		for _, p := range st.Profiles {
			if p.ID == id {
				return p.Active, st
			}
		}
		return false, st
	}
	if ok, _ := active(); ok {
		return nil
	}
	if err := Control("start", id); err != nil && !errors.Is(err, ErrBusy) {
		return err
	}
	deadline := time.Now().Add(wait)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
		ok, st := active()
		if ok && st.Busy == "" {
			return nil
		}
		if st.Busy == "" && st.Error != "" {
			return errors.New("the model does not start: " + st.Error)
		}
		if st.Busy == "" && !ok {
			// Another start (ErrBusy above) ended with a different model: ask for this one.
			if err := Control("start", id); err != nil && !errors.Is(err, ErrBusy) {
				return err
			}
		}
		if time.Now().After(deadline) {
			return errors.New("the model took too long to start")
		}
	}
}
