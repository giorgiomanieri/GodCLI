package server

import (
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/ollama"
)

// registerOllama: Ollama as Settings, Agents, Ollama shows and drives it: install, start,
// the models (download, delete) and the folder they are kept in.
func registerOllama(mux *http.ServeMux, a *authRoutes) {
	state := func(w http.ResponseWriter, r *http.Request, status int) {
		writeJSON(w, status, ollama.GetState(r.Context()))
	}
	mux.Handle("GET /api/ollama", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state(w, r, http.StatusOK)
	})))
	mux.Handle("POST /api/ollama/install", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := ollama.Install(); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		state(w, r, http.StatusAccepted)
	})))
	mux.Handle("POST /api/ollama/start", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := ollama.Start(r.Context()); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		state(w, r, http.StatusOK)
	})))
	mux.Handle("POST /api/ollama/pull", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if !readJSON(w, r, &body, 4096) {
			return
		}
		if err := ollama.Pull(body.Model); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		state(w, r, http.StatusAccepted)
	})))
	mux.Handle("POST /api/ollama/delete", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if !readJSON(w, r, &body, 4096) {
			return
		}
		if err := ollama.Delete(r.Context(), body.Model); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		state(w, r, http.StatusOK)
	})))
	mux.Handle("PUT /api/ollama/models-dir", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Dir string `json:"dir"`
		}
		if !readJSON(w, r, &body, 8192) {
			return
		}
		if err := ollama.SetModelsDir(body.Dir); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		state(w, r, http.StatusOK)
	})))
}
