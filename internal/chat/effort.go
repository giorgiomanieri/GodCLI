package chat

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

// claudeEfforts are the levels Claude Code's /effort takes.
var claudeEfforts = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}

// effortSwitch is the /effort line that moves a running Claude session to the
// effort a send asks for, or "" when nothing changes. It records the new level.
// Callers hold s.mu.
func effortSwitch(provider string, l *live, effort string) string {
	if provider != "claude" || !claudeEfforts[effort] || effort == l.effort {
		return ""
	}
	l.effort = effort
	return "/effort " + effort
}

// restartsForEffort: the message asks a running Codex session for another effort, which Codex only
// takes at its start, and the session can be closed for it now. A busy one keeps its effort: the
// next message to it once idle asks again. s.mu held.
func restartsForEffort(provider string, l *live, r SendRequest) bool {
	return provider == "codex" && l != nil && r.SwitchEffort && r.Effort != "" && r.Effort != l.effort &&
		l.ready && !l.asking && len(l.queue) == 0 && l.state != "working" && l.state != "waiting"
}

// claudeSettingsPath is the settings.json of the Claude account a session runs with.
func claudeSettingsPath(accountDir string) string {
	if accountDir != "" {
		return filepath.Join(accountDir, "settings.json")
	}
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return filepath.Join(v, "settings.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// keepEffortDefault undoes what /effort saves: below max it also becomes the
// default effort of new sessions (modelSettings.<model>.effortLevel), and an
// effort chosen for one GodCLI session must not change the others. It waits
// for the CLI to write the file and puts it back when that is the only change.
func keepEffortDefault(path string, before []byte, wait time.Duration) {
	if path == "" {
		return
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		time.Sleep(150 * time.Millisecond)
		after, err := os.ReadFile(path)
		if err != nil || bytes.Equal(after, before) {
			continue
		}
		if onlyEffortChanged(before, after) {
			_ = os.WriteFile(path, before, 0o644)
		}
		return
	}
}

// onlyEffortChanged reports whether two settings files differ only in the
// effortLevel of models in modelSettings.
func onlyEffortChanged(before, after []byte) bool {
	var a, b map[string]any
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(after, &b) != nil {
		return false
	}
	strip := func(m map[string]any) {
		ms, _ := m["modelSettings"].(map[string]any)
		for k, v := range ms {
			if mm, ok := v.(map[string]any); ok {
				delete(mm, "effortLevel")
				if len(mm) == 0 {
					delete(ms, k)
				}
			}
		}
		if ms != nil && len(ms) == 0 {
			delete(m, "modelSettings")
		}
	}
	strip(a)
	strip(b)
	return reflect.DeepEqual(a, b)
}

// switchEffort types /effort into a ready session and keeps the saved default.
func (s *Service) switchEffort(l *live, line string) {
	path := claudeSettingsPath(l.accountDir)
	before, err := os.ReadFile(path)
	_ = s.paste(l.terminalID, line)
	if err == nil && line != "/effort max" {
		go keepEffortDefault(path, before, 5*time.Second)
	}
	time.Sleep(300 * time.Millisecond)
}
