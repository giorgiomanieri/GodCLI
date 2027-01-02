package server

import (
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/setup"
)

// registerSetup installs in the background what the agents need and this computer lacks
// (package setup), and tells the interface how it goes.
func registerSetup(mux *http.ServeMux, a *authRoutes, d Deps) {
	mux.Handle("GET /api/setup", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if d.Setup == nil {
			writeJSON(w, http.StatusOK, setup.Status{Items: []setup.Item{}})
			return
		}
		writeJSON(w, http.StatusOK, d.Setup.Status())
	})))
	mux.Handle("POST /api/setup/retry", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) || d.Setup == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		d.Setup.Retry()
		writeJSON(w, http.StatusOK, d.Setup.Status())
	})))
	if d.Setup == nil || d.Ctx == nil {
		return
	}
	if d.Chat != nil {
		d.Setup.OnChange = func() { d.Chat.Bus.Broadcast(chat.Event{"type": "setup"}) }
	}
	go d.Setup.Run(d.Ctx)
}
