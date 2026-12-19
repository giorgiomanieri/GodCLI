package server

import (
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/plugins"
)

// registerPlugins adds the plugin routes and starts the enabled plugins'
// servers; they stop when d.Ctx ends.
func registerPlugins(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.DB == nil || d.DataDir == "" {
		return
	}
	svc := plugins.New(d.DB, d.DataDir)
	if d.Ctx != nil {
		svc.StartEnabled(d.Ctx)
	}
	registerPluginsWith(mux, a, svc)
}

func registerPluginsWith(mux *http.ServeMux, a *authRoutes, svc *plugins.Service) {
	p := &pluginRoutes{svc: svc}
	user := a.RequireUser
	// Managing plugins is done only from this computer: through the tunnel
	// these routes do not exist.
	local := func(h http.HandlerFunc) http.Handler { return localOnly(a.RequireUser(h)) }
	mux.Handle("GET /api/plugins", user(http.HandlerFunc(p.list)))
	mux.Handle("POST /api/plugins", local(p.install))
	mux.Handle("GET /api/plugins/{name}", local(p.get))
	mux.Handle("PATCH /api/plugins/{name}", local(p.patch))
	mux.Handle("DELETE /api/plugins/{name}", local(p.uninstall))
	mux.Handle("POST /api/plugins/{name}/update", local(p.update))
	mux.Handle("GET /api/plugins/{name}/build", local(p.buildInfo))
	mux.Handle("POST /api/plugins/{name}/build", local(p.build))
	mux.Handle("GET /api/plugins/{name}/frame", user(http.HandlerFunc(p.frame)))
	// The sandboxed frame sends no cookie: the token in the path is its access.
	mux.HandleFunc("GET /api/plugins/{name}/ui/{token}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		svc.ServeUI(w, r, r.PathValue("name"), r.PathValue("token"), r.PathValue("path"))
	})
	mux.Handle("/api/plugins/{name}/rpc/{path...}", user(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeRPC(w, r, r.PathValue("name"), r.PathValue("path"))
	})))
}

// localOnly answers 404 to requests that came through the tunnel.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type pluginRoutes struct{ svc *plugins.Service }

func writePluginError(w http.ResponseWriter, err error) {
	var pe *plugins.Error
	if errors.As(err, &pe) {
		writeJSON(w, pe.Status, map[string]string{"error": pe.Message, "code": pe.Code})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "plugin error", "code": "PLUGIN_ERROR"})
}

func (p *pluginRoutes) list(w http.ResponseWriter, r *http.Request) {
	list, err := p.svc.List(r.Context())
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": list})
}

func (p *pluginRoutes) install(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	pl, err := p.svc.Install(r.Context(), body.URL)
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, pl)
}

func (p *pluginRoutes) get(w http.ResponseWriter, r *http.Request) {
	pl, err := p.svc.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (p *pluginRoutes) patch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, &body, 1024) {
		return
	}
	if body.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enabled is required", "code": "BAD_REQUEST"})
		return
	}
	pl, err := p.svc.SetEnabled(r.Context(), r.PathValue("name"), *body.Enabled)
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (p *pluginRoutes) update(w http.ResponseWriter, r *http.Request) {
	pl, err := p.svc.Update(r.Context(), r.PathValue("name"))
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (p *pluginRoutes) uninstall(w http.ResponseWriter, r *http.Request) {
	if err := p.svc.Uninstall(r.Context(), r.PathValue("name")); err != nil {
		writePluginError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *pluginRoutes) buildInfo(w http.ResponseWriter, r *http.Request) {
	pl, err := p.svc.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		writePluginError(w, err)
		return
	}
	if pl.Build == nil {
		writeJSON(w, http.StatusOK, map[string]any{"declared": false, "command": nil, "approved": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"declared": true, "command": pl.Build.Command, "approved": pl.Build.Approved})
}

func (p *pluginRoutes) build(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm bool     `json:"confirm"`
		Command []string `json:"command"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	if !body.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the build must be confirmed", "code": "CONFIRM_REQUIRED"})
		return
	}
	res, err := p.svc.Build(r.Context(), r.PathValue("name"), body.Command)
	if err != nil {
		writePluginError(w, err)
		return
	}
	pl, _ := p.svc.Get(r.Context(), r.PathValue("name"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": res.OK, "exitCode": res.ExitCode, "output": res.Output, "plugin": pl})
}

func (p *pluginRoutes) frame(w http.ResponseWriter, r *http.Request) {
	u, err := p.svc.FrameURL(r.Context(), r.PathValue("name"))
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": u})
}
