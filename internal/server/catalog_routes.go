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
	mux.Handle("GET /api/sessions/claude/{id}/subagents", c.auth.RequireUser(http.HandlerFunc(c.subagents)))
	mux.Handle("GET /api/sessions/claude/{id}/subagents/{agentId}/messages", c.auth.RequireUser(http.HandlerFunc(c.subagentMessages)))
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

func (c *catalogRoutes) subagents(w http.ResponseWriter, r *http.Request) {
	out, err := c.cat.Subagents(r.Context(), r.PathValue("id"))
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list the subagents")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *catalogRoutes) subagentMessages(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if !catalog.ValidAgentID(agentID) {
		writeError(w, http.StatusBadRequest, "invalid agent id")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	page, err := c.cat.SubagentMessages(r.Context(), r.PathValue("id"), agentID, limit, offset)
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, "subagent not found")
	case errors.Is(err, catalog.ErrBadAgentID):
		writeError(w, http.StatusBadRequest, "invalid agent id")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not read the subagent")
	default:
		writeJSON(w, http.StatusOK, page)
	}
}
