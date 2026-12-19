package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/composer"
)

// registerComposer registers the routes of the message box: the "/" menu's
// commands and the permission mode of each session.
func registerComposer(mux *http.ServeMux, a *authRoutes, d Deps) {
	cr := &composerRoutes{auth: a, modes: &composer.Store{DB: d.DB}}
	cr.home, _ = os.UserHomeDir()
	if d.DataDir != "" {
		// The agents block's accounts: a session's commands come from the
		// account folder holding its transcript, a new session's from the active one.
		acc := agentcfg.New(d.DB, d.DataDir)
		cr.accountDir = func(ctx context.Context, provider, sessionID string) string {
			if sessionID != "" && d.Catalog != nil {
				if path := d.Catalog.Path(ctx, provider, sessionID); path != "" {
					return acc.ProfileOf(provider, path).Dir
				}
			}
			return acc.Active(ctx, provider).Dir
		}
	}
	if d.Catalog != nil {
		cr.known = d.Catalog.KnownFolder
	}
	if d.Chat != nil {
		d.Chat.SetPermissionModes(cr.modes)
		cr.running = d.Chat.RunningMode
		cr.restart = d.Chat.Restart
	}
	cr.register(mux)
}

type composerRoutes struct {
	auth  *authRoutes
	modes *composer.Store
	home  string
	// accountDir is the agent's folder for a session ("" = a new one).
	accountDir func(ctx context.Context, provider, sessionID string) string
	// known says a folder is a project GodCLI knows (its commands are read only then).
	known func(ctx context.Context, folder string) bool
	// running is the mode a session's CLI runs with; restart closes it at the end of its turn.
	running func(provider, sessionID string) (string, bool)
	restart func(provider, sessionID string) bool
}

func (cr *composerRoutes) register(mux *http.ServeMux) {
	h := func(f http.HandlerFunc) http.Handler { return cr.auth.RequireUser(f) }
	mux.Handle("GET /api/composer/{provider}/commands", h(cr.commands))
	mux.Handle("GET /api/composer/{provider}/mode", h(cr.mode))
	mux.Handle("PUT /api/composer/{provider}/mode", h(cr.setMode))
}

// target reads the agent from the path and the session from ?sessionId= ("" = a new session).
func (cr *composerRoutes) target(w http.ResponseWriter, r *http.Request) (provider, sessionID string, ok bool) {
	provider = r.PathValue("provider")
	if provider != "claude" && provider != "codex" {
		writeCoded(w, http.StatusNotFound, "UNKNOWN_PROVIDER", "unknown agent")
		return "", "", false
	}
	sessionID = r.URL.Query().Get("sessionId")
	if sessionID != "" && !composerSessionID(sessionID) {
		writeCoded(w, http.StatusBadRequest, "BAD_SESSION", "invalid session id")
		return "", "", false
	}
	return provider, sessionID, true
}

// composerSessionID accepts the ids Claude and Codex use.
func composerSessionID(id string) bool {
	if len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c == '-' || c == '_' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return id != ""
}

// commands answers GET /api/composer/{provider}/commands?sessionId=&cwd=: what
// the "/" menu offers. The project's own commands are read only from a folder
// GodCLI knows; another folder just gets the account's.
func (cr *composerRoutes) commands(w http.ResponseWriter, r *http.Request) {
	provider, sessionID, ok := cr.target(w, r)
	if !ok {
		return
	}
	src := composer.Sources{Home: cr.home}
	if cr.accountDir != nil {
		src.AccountDir = cr.accountDir(r.Context(), provider, sessionID)
	}
	if cwd := r.URL.Query().Get("cwd"); cwd != "" && filepath.IsAbs(cwd) && cr.known != nil {
		p := filepath.Clean(cwd)
		if info, err := os.Stat(p); err == nil && info.IsDir() && cr.known(r.Context(), p) {
			src.Project = p
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": composer.Commands(provider, src)})
}

// modeState is what the composer shows: the chosen mode, and the one the
// running CLI still has when they differ (it changes at the next start).
type modeState struct {
	Modes []string `json:"modes"`
	Mode  string   `json:"mode"`
	// Running is set while the session's CLI runs; RunningMode is then its mode.
	Running     bool   `json:"running"`
	RunningMode string `json:"runningMode,omitempty"`
	// Restarting says the CLI closes at the end of its turn to take the new mode.
	Restarting bool `json:"restarting,omitempty"`
}

func (cr *composerRoutes) state(ctx context.Context, provider, sessionID string) modeState {
	st := modeState{Modes: composer.Modes(provider), Mode: cr.modes.Mode(ctx, provider, sessionID)}
	if sessionID != "" && cr.running != nil {
		if m, ok := cr.running(provider, sessionID); ok {
			if m == "" {
				m = composer.ModeDefault
			}
			st.Running, st.RunningMode = true, m
		}
	}
	return st
}

// mode answers GET /api/composer/{provider}/mode?sessionId=: a session's
// permission mode, or with no session the one new sessions start with.
func (cr *composerRoutes) mode(w http.ResponseWriter, r *http.Request) {
	provider, sessionID, ok := cr.target(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, cr.state(r.Context(), provider, sessionID))
}

// setMode answers PUT /api/composer/{provider}/mode?sessionId= {mode}. The CLI
// takes its mode when it starts, so a running session whose mode changes is
// closed as soon as its turn ends (chat.Service.Restart): the next message
// resumes it in the new mode.
func (cr *composerRoutes) setMode(w http.ResponseWriter, r *http.Request) {
	provider, sessionID, ok := cr.target(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if !readJSON(w, r, &body, 1<<10) {
		return
	}
	if !composer.ValidMode(provider, body.Mode) {
		writeCoded(w, http.StatusBadRequest, "BAD_MODE", "this agent has no such permission mode")
		return
	}
	if err := cr.modes.SetMode(r.Context(), provider, sessionID, body.Mode); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	st := cr.state(r.Context(), provider, sessionID)
	if st.Running && st.RunningMode != body.Mode && cr.restart != nil {
		st.Restarting = cr.restart(provider, sessionID)
		if !st.Restarting {
			// Closed at once: the next message starts it in the new mode.
			st = cr.state(r.Context(), provider, sessionID)
		}
	}
	writeJSON(w, http.StatusOK, st)
}
