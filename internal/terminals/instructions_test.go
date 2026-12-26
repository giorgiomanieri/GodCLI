package terminals

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodexInstructionsSkipTheCmdShim(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	os.MkdirAll(filepath.Dir(script), 0o755)
	os.WriteFile(script, nil, 0o644)
	shim := filepath.Join(dir, "codex.cmd")
	m := &Manager{lookPath: func(n string) (string, error) {
		if n == "node" {
			return "node.exe", nil
		}
		return "", errors.New("no")
	}}
	path, args := m.withInstructions(shim, []string{"resume", "x"}, "# A\nb")
	if path != "node.exe" || !slices.Equal(args[:3], []string{script, "resume", "x"}) {
		t.Fatalf("%s %q", path, args)
	}
	if last := args[len(args)-1]; !strings.HasPrefix(last, `developer_instructions="# A\nb"`) {
		t.Fatalf("value: %s", last)
	}
	os.Remove(script)
	if path, args := m.withInstructions(shim, nil, "a"); path != shim || len(args) != 0 {
		t.Fatalf("without the script: %s %q", path, args)
	}
}
