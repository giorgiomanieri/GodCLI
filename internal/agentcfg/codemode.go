package agentcfg

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// CodeModeEnv is the variable that starts Claude Code in Code Mode. GodCLI
// passes it in the --settings of each launch: the user's settings.json is
// never written, and sessions started outside GodCLI keep following it.
const CodeModeEnv = "CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"

// CodeMode is the state of the switch.
type CodeMode struct {
	// Enabled is what the session (or a new session) starts with.
	Enabled bool `json:"enabled"`
	// General is the choice for new sessions; GeneralSet false when it follows
	// Claude's own settings (nothing chosen in GodCLI yet).
	General    bool `json:"general"`
	GeneralSet bool `json:"generalSet"`
	// Session is the mode the session was first started in (null: not started yet).
	Session   *bool  `json:"session"`
	SessionID string `json:"sessionId,omitempty"`
	// NeedsGit: on Windows Claude Code runs Code Mode only with Git for Windows (Bash).
	NeedsGit bool `json:"needsGit,omitempty"`
}

// GitBashFound reports whether Claude Code finds Git for Windows' Bash; always true elsewhere.
func GitBashFound() bool {
	if runtime.GOOS != "windows" {
		return true
	}
	var try []string
	if p := os.Getenv("CLAUDE_CODE_GIT_BASH_PATH"); p != "" {
		try = append(try, p)
	}
	if git, err := exec.LookPath("git"); err == nil {
		// ...\Git\cmd\git.exe or ...\Git\bin\git.exe
		root := filepath.Dir(filepath.Dir(git))
		try = append(try, filepath.Join(root, "bin", "bash.exe"))
	}
	for _, env := range []string{"ProgramFiles", "ProgramW6432", "LOCALAPPDATA"} {
		if base := os.Getenv(env); base != "" {
			try = append(try, filepath.Join(base, "Git", "bin", "bash.exe"), filepath.Join(base, "Programs", "Git", "bin", "bash.exe"))
		}
	}
	for _, p := range try {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// validSessionID accepts the ids Claude uses: letters, digits and dashes.
func validSessionID(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

func isOn(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func (s *Service) storedCodeMode(ctx context.Context, id string) (bool, bool) {
	if s.DB == nil {
		return false, false
	}
	var on int
	err := s.DB.QueryRowContext(ctx, "SELECT enabled FROM agentcfg_codemode WHERE session_id = ?", id).Scan(&on)
	return on != 0, err == nil
}

func (s *Service) storeCodeMode(ctx context.Context, id string, on bool) error {
	if s.DB == nil {
		return errors.New("no database")
	}
	v := 0
	if on {
		v = 1
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO agentcfg_codemode (session_id, enabled, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET enabled = excluded.enabled, updated_at = excluded.updated_at`, id, v, time.Now().Unix())
	return err
}

// configuredCodeMode is what Claude itself would do: the env of the active
// account's settings.json, else GodCLI's own environment, else on.
func (s *Service) configuredCodeMode(ctx context.Context) bool {
	o, err := readObjectFile(filepath.Join(s.Active(ctx, "claude").Dir, "settings.json"))
	if err == nil {
		var env map[string]any
		if json.Unmarshal(o.get("env"), &env) == nil {
			if v, ok := env[CodeModeEnv]; ok {
				switch x := v.(type) {
				case string:
					return isOn(x)
				case bool:
					return x
				case float64:
					return x != 0
				}
			}
		}
	}
	// Nothing set anywhere: Code Mode is on by default.
	if v, ok := os.LookupEnv(CodeModeEnv); ok {
		return isOn(v)
	}
	return true
}

// general is the choice for new sessions, and whether it was made in GodCLI.
func (s *Service) general(ctx context.Context) (bool, bool) {
	if on, ok := s.storedCodeMode(ctx, ""); ok {
		return on, true
	}
	return s.configuredCodeMode(ctx), false
}

// CodeMode reads the switch; sessionID "" asks about new sessions.
func (s *Service) CodeMode(ctx context.Context, sessionID string) (CodeMode, error) {
	if sessionID != "" && !validSessionID(sessionID) {
		return CodeMode{}, errInvalid("invalid session id")
	}
	g, set := s.general(ctx)
	cm := CodeMode{Enabled: g, General: g, GeneralSet: set, SessionID: sessionID, NeedsGit: !GitBashFound()}
	if sessionID != "" {
		if on, ok := s.storedCodeMode(ctx, sessionID); ok {
			cm.Session, cm.Enabled = &on, on
		}
	}
	return cm, nil
}

// SetCodeMode saves the choice for one session, or ("") for new sessions.
func (s *Service) SetCodeMode(ctx context.Context, sessionID string, on bool) (CodeMode, error) {
	if sessionID != "" && !validSessionID(sessionID) {
		return CodeMode{}, errInvalid("invalid session id")
	}
	if err := s.storeCodeMode(ctx, sessionID, on); err != nil {
		return CodeMode{}, err
	}
	return s.CodeMode(ctx, sessionID)
}

// sessionCodeMode is the mode a Claude launch uses. A session's first launch
// in GodCLI fixes its mode (the choice made for it, else the general one), so
// changing the general switch later does not change sessions already started;
// only the session's own switch does.
func (s *Service) sessionCodeMode(ctx context.Context, id string, wanted *bool) bool {
	if !validSessionID(id) {
		g, _ := s.general(ctx)
		return g
	}
	if on, ok := s.storedCodeMode(ctx, id); ok {
		return on
	}
	on, _ := s.general(ctx)
	if wanted != nil {
		on = *wanted
	}
	_ = s.storeCodeMode(ctx, id, on)
	return on
}
