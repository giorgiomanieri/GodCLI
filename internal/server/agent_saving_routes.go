package server

import (
	"log/slog"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/breakdown"
	"github.com/giorgiomanieri/godcli/internal/buildcheck"
	"github.com/giorgiomanieri/godcli/internal/rtk"
)

// Token saving: the rtk switch (internal/rtk), the build check switch (internal/buildcheck) and the
// breakdown of what a session sent to the model (internal/breakdown).
func registerAgentSaving(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.DataDir != "" {
		dir := d.DataDir
		// On by default: it is downloaded at the first start, in the background.
		if d.Ctx != nil {
			go func() {
				if err := rtk.Prepare(d.Ctx, dir); err != nil {
					slog.Warn("rtk not downloaded", "err", err)
				}
			}()
		}
		state := func(r *http.Request) map[string]any {
			out := map[string]any{"enabled": rtk.Enabled(dir), "installed": rtk.Installed(dir), "version": rtk.Version}
			if rtk.Installed(dir) {
				if g, err := rtk.ReadGain(r.Context(), dir); err == nil {
					out["gain"] = g
				}
			}
			return out
		}
		mux.Handle("GET /api/agents/rtk", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, state(r))
		})))
		mux.Handle("PUT /api/agents/rtk", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Enabled bool }
			if !readJSON(w, r, &body, 1<<10) {
				return
			}
			if err := rtk.SetEnabled(r.Context(), dir, body.Enabled); err != nil {
				writeCoded(w, http.StatusBadGateway, "RTK_FAILED", err.Error())
				return
			}
			writeJSON(w, http.StatusOK, state(r))
		})))
	}
	if d.DataDir != "" {
		dir := d.DataDir
		state := func() map[string]any { return map[string]any{"enabled": buildcheck.Enabled(dir)} }
		mux.Handle("GET /api/agents/build-check", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, state())
		})))
		mux.Handle("PUT /api/agents/build-check", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Enabled bool }
			if !readJSON(w, r, &body, 1<<10) {
				return
			}
			if err := buildcheck.SetEnabled(dir, body.Enabled); err != nil {
				writeError(w, http.StatusInternalServerError, "build check not saved")
				return
			}
			writeJSON(w, http.StatusOK, state())
		})))
	}
	if d.Chat != nil {
		svc := d.Chat
		state := func() map[string]any { return map[string]any{"enabled": svc.GoesOnAlone()} }
		mux.Handle("GET /api/agents/unattended", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, state())
		})))
		mux.Handle("PUT /api/agents/unattended", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Enabled bool }
			if !readJSON(w, r, &body, 1<<10) {
				return
			}
			if err := svc.SetGoesOnAlone(body.Enabled); err != nil {
				writeError(w, http.StatusInternalServerError, "setting not saved")
				return
			}
			writeJSON(w, http.StatusOK, state())
		})))
	}
	if d.Catalog != nil {
		cat := d.Catalog
		mux.Handle("GET /api/sessions/breakdown", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("provider") != "claude" {
				writeCoded(w, http.StatusNotFound, "UNSUPPORTED", "only Claude sessions")
				return
			}
			path := cat.Path(r.Context(), "claude", q.Get("id"))
			if path == "" {
				writeCoded(w, http.StatusNotFound, "NO_TRANSCRIPT", "no transcript yet")
				return
			}
			rep, err := breakdown.File(path)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "transcript not readable")
				return
			}
			writeJSON(w, http.StatusOK, rep)
		})))
	}
}
