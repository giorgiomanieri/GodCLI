package browser

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chromeext"
)

// personChrome is a browser of the person's: its program and the folder of its profiles.
type personChrome struct{ exe, data string }

// personChromes are the browsers that may have GodCLI's extension (a variable for the tests).
var personChromes = func() []personChrome {
	// A test never reaches the real browser: it would open windows on the person's screen.
	if testing.Testing() {
		return nil
	}
	var out []personChrome
	for _, exe := range candidates() {
		vendor := []string{"Google", "Chrome"}
		if n := filepath.Base(exe); n == "msedge.exe" || n == "Microsoft Edge" {
			vendor = []string{"Microsoft", "Edge"}
		}
		data := ""
		if runtime.GOOS == "windows" {
			data = filepath.Join(append(append([]string{os.Getenv("LOCALAPPDATA")}, vendor...), "User Data")...)
		} else if home, err := os.UserHomeDir(); err == nil {
			last := filepath.Join(vendor...)
			if vendor[0] == "Microsoft" {
				last = "Microsoft Edge"
			}
			data = filepath.Join(home, "Library", "Application Support", last)
		}
		if info, err := os.Stat(exe); err == nil && info.Mode().IsRegular() && filepath.IsAbs(data) {
			out = append(out, personChrome{exe, data})
		}
	}
	return out
}

// startPerson opens the person's browser as they would: no DevTools, no job, it outlives GodCLI
// (a variable for the tests).
var startPerson = func(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// How long to wait for the extension: of a browser already open (it tries again every 30 s),
// and of one just started. Together they stay under the 90 s of a tool call.
var (
	waitOpen    = 35 * time.Second
	waitStarted = 35 * time.Second
)

// extensionProfile is the profile folder under data that has GodCLI's extension ("" for none).
// Of the browser's settings only that entry is looked at.
func extensionProfile(data string) string {
	files, _ := filepath.Glob(filepath.Join(data, "*", "Secure Preferences"))
	more, _ := filepath.Glob(filepath.Join(data, "*", "Preferences"))
	type found struct {
		dir string
		at  time.Time
	}
	var all []found
	for _, f := range append(files, more...) {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var p struct {
			Extensions struct {
				Settings map[string]struct {
					Path string `json:"path"`
				} `json:"settings"`
			} `json:"extensions"`
		}
		if json.Unmarshal(raw, &p) != nil || p.Extensions.Settings[chromeext.ID].Path == "" {
			continue
		}
		if info, err := os.Stat(f); err == nil {
			all = append(all, found{filepath.Base(filepath.Dir(f)), info.ModTime()})
		}
	}
	if len(all) == 0 {
		return ""
	}
	// In several profiles: the one used last.
	sort.SliceStable(all, func(i, j int) bool { return all[i].at.After(all[j].at) })
	return all[0].dir
}

// running reports whether the browser of data is open: it keeps a lock file there.
func (c personChrome) running() bool {
	name := "SingletonLock"
	if runtime.GOOS == "windows" {
		name = "lockfile"
	}
	_, err := os.Lstat(filepath.Join(c.data, name))
	return err == nil
}

// reachChrome waits for the extension, opening the person's browser when it is closed.
func (m *Manager) reachChrome(ctx context.Context) error {
	if m.Bridge.Connected() {
		return nil
	}
	// One at a time: two agents asking together open one window.
	m.opening.Lock()
	defer m.opening.Unlock()
	if m.Bridge.Connected() {
		return nil
	}
	for _, c := range personChromes() {
		profile := extensionProfile(c.data)
		if profile == "" {
			continue
		}
		if c.running() && m.Bridge.wait(ctx, waitOpen) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := startPerson(c.exe, "--profile-directory="+profile); err != nil {
			return errf(502, "BROWSER_START_FAILED", "the user's Chrome did not start: "+err.Error())
		}
		if m.Bridge.wait(ctx, waitStarted) {
			return nil
		}
		return ErrNoChrome
	}
	return ErrNoChrome
}

// wait reports whether the extension connects within d.
func (b *Bridge) wait(ctx context.Context, d time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for !b.Connected() {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
		}
	}
	return true
}
