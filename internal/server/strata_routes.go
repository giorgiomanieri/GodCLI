package server

import (
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/localagent"
	"github.com/giorgiomanieri/godcli/internal/strata"
)

// registerStrata: the local Strata server, as Settings, Agents, Strata shows and drives it.
// Only from this computer: starting a model takes the graphics card.
func registerStrata(mux *http.ServeMux, a *authRoutes) {
	mux.Handle("GET /api/strata/server", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, strata.State(r.Context()))
	})))
	// The local tasks (MCP tool local_agent) of a session, for its chat rows.
	mux.Handle("GET /api/localagent/runs", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		writeJSON(w, http.StatusOK, localagent.Runs(q.Get("provider"), q.Get("sessionId")))
	})))
	mux.Handle("POST /api/strata/server", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Action  string `json:"action"`
			Profile string `json:"profile"`
		}
		if !readJSON(w, r, &body, 4096) {
			return
		}
		if err := strata.Control(body.Action, body.Profile); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, strata.ErrBusy) {
				status = http.StatusConflict
			}
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, strata.State(r.Context()))
	})))
}
