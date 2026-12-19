package server

import (
	"net/http"
	"os"

	"github.com/giorgiomanieri/godcli/internal/agents"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

type agentRoutes struct {
	auth  *authRoutes
	svc   *agents.Service
	terms *terminals.Manager
}

func (a *agentRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/agents", a.auth.RequireUser(http.HandlerFunc(a.list)))
	mux.Handle("POST /api/agents/{provider}/update", a.auth.RequireUser(http.HandlerFunc(a.update)))
}

func (a *agentRoutes) list(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.svc.List(r.Context()))
}

// update runs the CLI's own updater in a terminal the user watches.
func (a *agentRoutes) update(w http.ResponseWriter, r *http.Request) {
	p := r.PathValue("provider")
	if p != "claude" && p != "codex" {
		writeError(w, http.StatusNotFound, "unknown agent")
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "no home folder")
		return
	}
	t, err := a.terms.Start(terminals.Request{Kind: terminals.Kind(p), Dir: home, Update: true, Cols: 120, Rows: 30})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.svc.ForgetVersion(p)
	writeJSON(w, http.StatusOK, map[string]string{"terminalId": t.ID})
}
