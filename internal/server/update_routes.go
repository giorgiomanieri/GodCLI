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

func (u *updateRoutes) register(mux *http.ServeMux) {
	// A phone may update too: only a release signed with GodCLI's key installs, and a
	// version that does not come up is replaced by the previous one (update.Watch).
	local := func(h http.HandlerFunc) http.Handler { return u.auth.RequireUser(h) }
	mux.Handle("GET /api/update", local(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, u.svc.Status()) }))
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
