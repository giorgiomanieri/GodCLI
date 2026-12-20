package server

import (
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/localagent"
)

// registerLocalAgentRuns: the tasks a session handed to local_agent, for its chat rows.
func registerLocalAgentRuns(mux *http.ServeMux, a *authRoutes) {
	mux.Handle("GET /api/localagent/runs", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		writeJSON(w, http.StatusOK, localagent.Runs(q.Get("provider"), q.Get("sessionId")))
	})))
}
