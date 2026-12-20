package strata

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// Profile is a model configuration `strata launch` saved (Strata\launch\<id>.json).
type Profile struct {
	ID    string `json:"id"`
	Model string `json:"model"`
	// Context is the window it serves, 0 when the file does not say.
	Context int  `json:"context,omitempty"`
	Active  bool `json:"active"`
}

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

func strataRoot() string {
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		return filepath.Join(la, "Strata")
	}
	return ""
}

func strataCmd() string {
	p := filepath.Join(strataRoot(), "terminal", "current", "bin", "strata.cmd")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// Profiles lists the saved launch configurations.
func profiles() []Profile {
	dir := filepath.Join(strataRoot(), "launch")
	ents, _ := os.ReadDir(dir)
	var out []Profile
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".json") || strings.HasSuffix(n, ".choices.json") {
			continue
		}
		var f struct {
			Model string   `json:"model_name"`
			Args  []string `json:"args"`
		}
		raw, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil || json.Unmarshal(raw, &f) != nil {
			continue
		}
		p := Profile{ID: strings.TrimSuffix(n, ".json"), Model: f.Model}
		for i, a := range f.Args {
			if a == "--max-context" && i+1 < len(f.Args) {
				var c int
				if json.Unmarshal([]byte(f.Args[i+1]), &c) == nil {
					p.Context = c
				}
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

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
