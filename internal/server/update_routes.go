package server

import (
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/update"
)

type updateRoutes struct {
	auth *authRoutes
	svc  *update.Service
	// restart closes GodCLI so the new version starts.
	restart func()
}

// updateStatus is the update status, and whether the one asking can act on it.
type updateStatus struct {
	update.Status
	// Local is false through the tunnel (a phone): checking and restarting are for the computer.
	Local bool `json:"local"`
}

func updateStatusFor(s update.Status, r *http.Request) updateStatus {
	return updateStatus{Status: s, Local: !fromTunnel(r)}
}

func (u *updateRoutes) register(mux *http.ServeMux) {
	// Updates are checked and installed from the computer: a phone only reads the
	// status (the gate refuses it the rest, managedPaths), and "local" tells the
	// interface so, which then shows no buttons there.
	local := func(h http.HandlerFunc) http.Handler { return u.auth.RequireUser(h) }
	mux.Handle("GET /api/update", local(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, updateStatusFor(u.svc.Status(), r)) }))
	mux.Handle("POST /api/update/check", local(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, u.svc.Check(r.Context())) }))
	mux.Handle("POST /api/update/restart", local(func(w http.ResponseWriter, r *http.Request) {
		if u.svc.Status().State != "ready" {
			writeCoded(w, http.StatusConflict, "UPDATE_NOT_READY", "No update is ready.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"restarting": true})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		go u.restart()
	}))
}
