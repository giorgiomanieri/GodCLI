package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/giorgiomanieri/godcli/internal/catalog"
)

type catalogRoutes struct {
	auth *authRoutes
	cat  *catalog.Catalog
}

func (c *catalogRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/projects", c.auth.RequireUser(http.HandlerFunc(c.projects)))
	mux.Handle("GET /api/projects/sessions", c.auth.RequireUser(http.HandlerFunc(c.sessions)))
	mux.Handle("GET /api/sessions/{provider}/{id}/messages", c.auth.RequireUser(http.HandlerFunc(c.messages)))
}

func (c *catalogRoutes) projects(w http.ResponseWriter, r *http.Request) {
	out, err := c.cat.Projects(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list projects")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *catalogRoutes) sessions(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := c.cat.Sessions(r.Context(), r.URL.Query().Get("path"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list sessions")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *catalogRoutes) messages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	page, err := c.cat.Messages(r.Context(), r.PathValue("provider"), r.PathValue("id"), limit, offset)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the session")
		return
	}
	writeJSON(w, http.StatusOK, page)
}
