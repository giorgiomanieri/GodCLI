package server

import (
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/sysload"
)

// registerSystemLoad serves the CPU, GPU and memory load for the gauges of the session bar.
func registerSystemLoad(mux *http.ServeMux, a *authRoutes) {
	mux.Handle("GET /api/system/load", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, sysload.Current())
	})))
}
