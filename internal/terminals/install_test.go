package terminals

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// A missing Claude Code comes from its native installer (no Node.js), a missing Codex from npm;
// a present CLI runs its own updater.
func TestUpdateInstallsMissingCLI(t *testing.T) {
	m := NewManager()
	present := map[string]bool{"npm": true, "powershell": true, "bash": true}
	m.lookPath = func(name string) (string, error) {
		if present[name] {
			return "/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	path, args, err := m.commandFor(Request{Kind: Codex, Update: true})
	if err != nil || path != "/bin/npm" || !slices.Equal(args, []string{"install", "-g", "@openai/codex@latest"}) {
		t.Fatalf("codex: %q %q %v", path, args, err)
	}
	delete(present, "npm")
	path, args, err = m.commandFor(Request{Kind: Claude, Update: true})
	want := "install.sh"
	if runtime.GOOS == "windows" {
		want = "install.ps1"
	}
	if err != nil || len(args) == 0 || !strings.Contains(args[len(args)-1], want) || strings.Contains(path, "npm") {
		t.Fatalf("claude without npm: %q %q %v", path, args, err)
	}
	for _, kind := range []Kind{Codex, Claude} {
		if _, _, err := m.commandFor(Request{Kind: kind}); err == nil {
			t.Fatalf("%s: a session started without the CLI", kind)
		}
	}
	// Codex without Node.js: winget brings it on Windows, elsewhere the error says what is missing.
	present["winget"] = true
	_, args, err = m.commandFor(Request{Kind: Codex, Update: true})
	if runtime.GOOS == "windows" {
		if err != nil || !strings.Contains(args[len(args)-1], "OpenJS.NodeJS.LTS") || !strings.Contains(args[len(args)-1], "@openai/codex@latest") {
			t.Fatalf("codex via winget: %q %v", args, err)
		}
	} else if err == nil {
		t.Fatal("no npm: no error")
	}
	present["codex"] = true
	if path, args, err := m.commandFor(Request{Kind: Codex, Update: true}); err != nil || path != "/bin/codex" || !slices.Equal(args, []string{"update"}) {
		t.Fatalf("installed codex: %q %q %v", path, args, err)
	}
}
