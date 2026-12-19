package terminals

import (
	"errors"
	"slices"
	"testing"
)

// A missing CLI is installed with npm by the update button; a present one runs its own updater.
func TestUpdateInstallsMissingCLI(t *testing.T) {
	m := NewManager()
	present := map[string]bool{"npm": true}
	m.lookPath = func(name string) (string, error) {
		if present[name] {
			return "/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	for kind, pkg := range map[Kind]string{Codex: "@openai/codex@latest", Claude: "@anthropic-ai/claude-code@latest"} {
		path, args, err := m.commandFor(Request{Kind: kind, Update: true})
		if err != nil || path != "/bin/npm" || !slices.Equal(args, []string{"install", "-g", pkg}) {
			t.Fatalf("%s: %q %q %v", kind, path, args, err)
		}
		if _, _, err := m.commandFor(Request{Kind: kind}); err == nil {
			t.Fatalf("%s: a session started without the CLI", kind)
		}
	}
	present["codex"] = true
	if path, args, err := m.commandFor(Request{Kind: Codex, Update: true}); err != nil || path != "/bin/codex" || !slices.Equal(args, []string{"update"}) {
		t.Fatalf("installed codex: %q %q %v", path, args, err)
	}
	delete(present, "npm")
	if _, _, err := m.commandFor(Request{Kind: Claude, Update: true}); err == nil {
		t.Fatal("no npm: no error")
	}
}
