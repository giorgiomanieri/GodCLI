package server

import (
	"encoding/json"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/settings"
)

// settingsRoutes are the user's settings (docs/SETTINGS.md). They work
// through the tunnel too: a phone may change the theme or its notifications.
type settingsRoutes struct {
	auth  *authRoutes
	store *settings.Store
}

func (s *settingsRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/settings", s.auth.RequireUser(http.HandlerFunc(s.get)))
	mux.Handle("PUT /api/settings", s.auth.RequireUser(http.HandlerFunc(s.put)))
}

func (s *settingsRoutes) get(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	st, err := s.store.Get(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings not readable")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *settingsRoutes) put(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if !jsonRequest(r) {
		writeError(w, http.StatusUnsupportedMediaType, "the body must be sent as application/json")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&patch); err != nil || patch == nil {
		writeCoded(w, http.StatusBadRequest, "SETTINGS_INVALID", "The settings must be a JSON object.")
		return
	}
	// How the program starts on the computer is changed only from the computer.
	if fromTunnel(r) {
		delete(patch, "desktop")
	}
	u, _ := UserFrom(r.Context())
	st, err := s.store.Update(r.Context(), u.ID, patch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings not saved")
		return
	}
	writeJSON(w, http.StatusOK, st)
}
