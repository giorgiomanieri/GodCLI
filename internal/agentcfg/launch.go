package agentcfg

import (
	"context"
	"os"
	"path/filepath"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
)

// Launch decides how a CLI starts: a resumed session in the account whose
// folder holds its transcript, a new one in the active account; Claude with
// the session's Code Mode.
func (s *Service) Launch(ctx context.Context, r chat.LaunchRequest) chat.Launch {
	acc := s.launchAccount(ctx, r)
	s.keepGlobalInstructions(acc)
	out := chat.Launch{Env: EnvFor(acc)}
	if r.Provider == "codex" {
		out.CodexHome = acc.Dir
		return out
	}
	v := "0"
	if s.sessionCodeMode(ctx, r.SessionID, r.CodeMode) {
		v = "1"
	}
	out.SettingsEnv = map[string]string{CodeModeEnv: v}
	return out
}

// AccountEnv is the environment of the account a start would use, without starting anything.
func (s *Service) AccountEnv(ctx context.Context, r chat.LaunchRequest) []string {
	return EnvFor(s.launchAccount(ctx, r))
}

func (s *Service) launchAccount(ctx context.Context, r chat.LaunchRequest) Account {
	if !r.Resume {
		return s.Active(ctx, r.Provider)
	}
	path := r.Transcript
	if _, err := os.Stat(path); path == "" || err != nil {
		if found := s.findTranscript(r.Provider, r.SessionID); found != "" {
			path = found
		}
	}
	return s.ProfileOf(r.Provider, path)
}

// ExtraRoots are the transcript folders of GodCLI's profiles, for the catalog.
func (s *Service) ExtraRoots() []catalog.Roots {
	var out []catalog.Roots
	for _, a := range s.Profiles("claude")[1:] {
		out = append(out, catalog.Roots{ClaudeProjects: filepath.Join(a.Dir, "projects")})
	}
	for _, a := range s.Profiles("codex")[1:] {
		out = append(out, catalog.Roots{CodexSessions: filepath.Join(a.Dir, "sessions")})
	}
	return out
}
