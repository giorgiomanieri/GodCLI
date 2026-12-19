package chat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/terminals"
)

func TestSettingsWithEnv(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "claude-hooks-settings.json")
	os.WriteFile(base, HookSettings("C:/godcli.exe"), 0o600)
	s := New(Config{Terminals: terminals.NewManager(), ClaudeSettings: base})
	if s.settingsWith(nil) != base {
		t.Fatal("no env: the plain file")
	}
	p := s.settingsWith(map[string]string{"X": "1"})
	if p == base || filepath.Dir(p) != dir {
		t.Fatalf("path: %s", p)
	}
	var doc map[string]any
	data, _ := os.ReadFile(p)
	if json.Unmarshal(data, &doc) != nil || doc["hooks"] == nil || doc["env"].(map[string]any)["X"] != "1" {
		t.Fatalf("content: %s", data)
	}
	if s.settingsWith(map[string]string{"X": "1"}) != p || s.settingsWith(map[string]string{"X": "0"}) == p {
		t.Fatal("one file per env")
	}
}

type fakeLauncher struct{ got []LaunchRequest }

func (f *fakeLauncher) Launch(_ context.Context, r LaunchRequest) Launch {
	f.got = append(f.got, r)
	return Launch{Env: []string{"CLAUDE_CONFIG_DIR=C:/p"}}
}

func TestRestartWaitsForIdle(t *testing.T) {
	s := New(Config{Terminals: terminals.NewManager()})
	idle := key{"claude", "idle-1"}
	busy := key{"claude", "busy-1"}
	s.running[idle] = &live{terminalID: "t1", ready: true, state: "idle", accountDir: "C:/p"}
	s.byTerminal["t1"] = idle
	s.running[busy] = &live{terminalID: "t2", ready: true, state: "working"}
	s.byTerminal["t2"] = busy
	if dirs := s.RunningDirs("claude"); len(dirs) != 2 {
		t.Fatalf("dirs: %v", dirs)
	}
	if s.Restart("claude", "idle-1") {
		t.Fatal("idle session waits")
	}
	if s.TerminalOf("claude", "idle-1") != "" {
		t.Fatal("idle session still running")
	}
	if !s.Restart("claude", "busy-1") || s.TerminalOf("claude", "busy-1") == "" {
		t.Fatal("busy session closed mid-turn")
	}
	s.endTurn(busy, "done")
	if s.TerminalOf("claude", "busy-1") != "" {
		t.Fatal("not closed at the end of the turn")
	}
	if s.Restart("claude", "none") {
		t.Fatal("unknown session")
	}
	s.running[key{"claude", "a"}] = &live{terminalID: "t3", ready: false}
	if s.RestartAll("claude") != 1 {
		t.Fatal("RestartAll")
	}
	if accountDir([]string{"X=1", "CODEX_HOME=D:/c"}) != "D:/c" || accountDir(nil) != "" {
		t.Fatal("accountDir")
	}
	f := &fakeLauncher{}
	s.SetLauncher(f)
	if l := s.launchFor(context.Background(), LaunchRequest{Provider: "claude"}); len(l.Env) != 1 || len(f.got) != 1 {
		t.Fatal("launcher not used")
	}
}
