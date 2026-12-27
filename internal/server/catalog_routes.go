package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

type catalogRoutes struct {
	auth *authRoutes
	cat  *catalog.Catalog
	// running reports a session with an open terminal in GodCLI; nil means none is.
	running func(provider, id string) bool
	// end closes a session's CLI, also during a turn; false when it did not exit.
	end func(provider, id string) bool
	// nest puts a session under the one that started it, once; nil without the sidebar's store.
	nest func(ctx context.Context, child, parent sidebar.Ref) (bool, error)
	// nested runs after nest put some session there.
	nested func(ctx context.Context)
}

func (c *catalogRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/projects", c.auth.RequireUser(http.HandlerFunc(c.projects)))
	mux.Handle("GET /api/projects/sessions", c.auth.RequireUser(http.HandlerFunc(c.sessions)))
	mux.Handle("GET /api/sessions/{provider}/{id}", c.auth.RequireUser(http.HandlerFunc(c.oneSession)))
	mux.Handle("GET /api/sessions/{provider}/{id}/messages", c.auth.RequireUser(http.HandlerFunc(c.messages)))
	mux.Handle("GET /api/sessions/claude/{id}/subagents", c.auth.RequireUser(http.HandlerFunc(c.subagents)))
	mux.Handle("GET /api/sessions/claude/{id}/subagents/{agentId}/messages", c.auth.RequireUser(http.HandlerFunc(c.subagentMessages)))
	mux.Handle("PATCH /api/projects", c.auth.RequireUser(http.HandlerFunc(c.patchProject)))
	mux.Handle("GET /api/archived", c.auth.RequireUser(http.HandlerFunc(c.archived)))
	mux.Handle("POST /api/trash/empty", c.auth.RequireUser(http.HandlerFunc(c.emptyTrash)))
	mux.Handle("PATCH /api/sessions/{provider}/{id}", c.auth.RequireUser(http.HandlerFunc(c.patchSession)))
	mux.Handle("DELETE /api/sessions/{provider}/{id}", c.auth.RequireUser(http.HandlerFunc(c.deleteSession)))
	mux.Handle("GET /api/search", c.auth.RequireUser(http.HandlerFunc(c.search)))
	mux.Handle("GET /api/folders", c.auth.RequireUser(http.HandlerFunc(c.folders)))
	mux.Handle("POST /api/folders", c.auth.RequireUser(http.HandlerFunc(c.newFolder)))
	mux.Handle("POST /api/projects", c.auth.RequireUser(http.HandlerFunc(c.addProject)))
}

// knownProvider is a provider whose sessions the catalog lists.
func knownProvider(p string) bool {
	return p == string(transcript.ProviderClaude) || p == string(transcript.ProviderCodex) || transcript.IsMirrored(transcript.Provider(p))
}

func (c *catalogRoutes) patchProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path     string  `json:"path"`
		Name     *string `json:"name"`
		Pinned   *bool   `json:"pinned"`
		Archived *bool   `json:"archived"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	out, err := c.cat.SetProject(r.Context(), body.Path, catalog.ProjectPatch{Name: body.Name, Pinned: body.Pinned, Archived: body.Archived})
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeCoded(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not change the project")
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

func (c *catalogRoutes) archived(w http.ResponseWriter, r *http.Request) {
	out, err := c.cat.Archived(r.Context())
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not list the archive")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *catalogRoutes) patchSession(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	var body struct {
		Title    *string `json:"title"`
		Pinned   *bool   `json:"pinned"`
		Archived *bool   `json:"archived"`
	}
	if !readJSON(w, r, &body, 16<<10) {
		return
	}
	if !knownProvider(provider) {
		writeCoded(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
		return
	}
	out, err := c.cat.SetSession(r.Context(), provider, id, catalog.SessionPatch{Title: body.Title, Pinned: body.Pinned, Archived: body.Archived})
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeCoded(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not change the session")
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// emptyTrash answers POST /api/trash/empty: everything in the trash goes for good now, except the
// sessions open in a terminal (counted in kept).
func (c *catalogRoutes) emptyTrash(w http.ResponseWriter, r *http.Request) {
	out, err := c.cat.PurgeTrash(r.Context(), time.Time{}, c.running)
	if err != nil && out.Sessions == 0 && out.Projects == 0 {
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not empty the trash")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (c *catalogRoutes) deleteSession(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	if !knownProvider(provider) {
		writeCoded(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
		return
	}
	// An open session is closed first, also in the middle of a turn: its CLI would write the
	// transcript again. One that has no transcript is not closed for nothing.
	if c.running != nil && c.running(provider, id) && c.cat.Path(r.Context(), provider, id) != "" {
		if c.end == nil || !c.end(provider, id) {
			writeCoded(w, http.StatusConflict, "SESSION_RUNNING", "the session is open in a terminal and could not be closed")
			return
		}
	}
	err := c.cat.Delete(r.Context(), provider, id)
	// Windows may hold the files of a CLI that has just exited for a moment more.
	for i := 0; i < 10 && err != nil && !errors.Is(err, catalog.ErrNotFound) && r.Context().Err() == nil; i++ {
		time.Sleep(300 * time.Millisecond)
		err = c.cat.Delete(r.Context(), provider, id)
	}
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeCoded(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not delete the session")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (c *catalogRoutes) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	text := q.Get("q")
	limit, _ := strconv.Atoi(q.Get("limit"))
	if utf8.RuneCountInString(text) < 2 || len(text) > 1000 {
		writeJSON(w, http.StatusOK, catalog.SearchResults{Results: []catalog.SearchResult{}})
		return
	}
	out, err := c.cat.Search(r.Context(), text, limit)
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not search")
		return
	}
	writeJSON(w, http.StatusOK, out)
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
	// serverNow lets the interface count the cache's time left with its own clock corrected.
	writeJSON(w, http.StatusOK, struct {
		transcript.Page
		ServerNow int64 `json:"serverNow"`
	}{page, time.Now().UnixMilli()})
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
	c.nestOutside(r.Context(), r.PathValue("id"), out)
	c.addSteps(r.Context(), r.PathValue("id"), out)
	writeJSON(w, http.StatusOK, out)
}

// addSteps gives the agents at work the steps they keep in the session's project.
func (c *catalogRoutes) addSteps(ctx context.Context, id string, list []catalog.Subagent) {
	project := ""
	for i := range list {
		if !list[i].Running || list[i].SessionID != "" {
			continue
		}
		if project == "" {
			s, err := c.cat.Session(ctx, string(transcript.ProviderClaude), id)
			if err != nil || s.Cwd == "" {
				return
			}
			project = s.Cwd
		}
		list[i].Steps = coda.AgentSteps(project, list[i].AgentID)
	}
}

// oneSession answers a session by its id, also one the lists leave out (not one in the trash).
func (c *catalogRoutes) oneSession(w http.ResponseWriter, r *http.Request) {
	s, err := c.cat.Session(r.Context(), r.PathValue("provider"), r.PathValue("id"))
	switch {
	case errors.Is(err, catalog.ErrNotFound), err == nil && s.Archived:
		writeCoded(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not read the session")
	default:
		writeJSON(w, http.StatusOK, s)
	}
}

// recentWork is how long ago a session started from another's shell may have worked and still be
// put under it: older ones stay where the person is used to seeing them.
const recentWork = 24 * time.Hour

// nestOutside puts the sessions a Claude session started from its shell under it.
func (c *catalogRoutes) nestOutside(ctx context.Context, parent string, list []catalog.Subagent) {
	if c.nest == nil {
		return
	}
	any := false
	for _, a := range list {
		if a.SessionID == "" {
			continue
		}
		if at, err := time.Parse(time.RFC3339, a.LastTimestamp); err != nil || time.Since(at) > recentWork {
			continue
		}
		// Refused (too deep, a cycle): it stays at the top.
		did, _ := c.nest(ctx, sidebar.Ref{Provider: a.Provider, ID: a.SessionID}, sidebar.Ref{Provider: string(transcript.ProviderClaude), ID: parent})
		any = any || did
	}
	if any && c.nested != nil {
		c.nested(ctx)
	}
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
