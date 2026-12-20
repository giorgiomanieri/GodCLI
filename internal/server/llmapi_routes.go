package server

import (
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/llmapi"
)

// registerLLMAPI: the OpenAI-compatible APIs of Settings, Agents, API. Keys go in, never out.
func registerLLMAPI(mux *http.ServeMux, a *authRoutes, dataDir string) {
	if dataDir != "" {
		llmapi.Init(dataDir)
	}
	list := func(w http.ResponseWriter, status int) {
		eps, err := llmapi.PublicList()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, status, map[string]any{"endpoints": eps, "presets": llmapi.Presets})
	}
	mux.Handle("GET /api/llmapi", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		list(w, http.StatusOK)
	})))
	mux.Handle("PUT /api/llmapi/endpoints/{id}", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c llmapi.Change
		if !readJSON(w, r, &c, 64<<10) {
			return
		}
		if _, err := llmapi.Save(r.PathValue("id"), c); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		list(w, http.StatusOK)
	})))
	mux.Handle("DELETE /api/llmapi/endpoints/{id}", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := llmapi.Delete(r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		list(w, http.StatusOK)
	})))
	mux.Handle("POST /api/llmapi/endpoints/{id}/models", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := llmapi.FetchModels(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		list(w, http.StatusOK)
	})))
}
