package agentcfg

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
)

// Launch decides how a CLI starts: a resumed session in the account whose
// folder holds its transcript, a new one in the active account; Claude with
// the session's Code Mode.
func (s *Service) Launch(ctx context.Context, r chat.LaunchRequest) chat.Launch {
	var acc Account
	if r.Resume {
		acc = s.ProfileOf(r.Provider, r.Transcript)
	} else {
		acc = s.Active(ctx, r.Provider)
	}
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
	if s.sessionLocal(ctx, r.SessionID, r.Model) {
		srv, err := strataFind(ctx)
		if err != nil {
			out.Err = fmt.Errorf("%w. Start a model with: strata launch", err)
			return out
		}
		for k, val := range srv.env() {
			out.SettingsEnv[k] = val
		}
		out.Local = true
	}
	return out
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
