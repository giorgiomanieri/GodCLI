package server

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
)

// sidebarRoutes serve what the sidebar arranges: nested sessions, folder colours, worktrees,
// favourites, and which sessions run now.
type sidebarRoutes struct {
	auth  *authRoutes
	store *sidebar.Store
	cat   *catalog.Catalog
	db    *sql.DB
	// live follows the chat's events (nil without the chat: nothing runs).
	live *sidebar.Live
}

// registerSidebar registers the routes of the sidebar block.
func registerSidebar(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.DB == nil {
		return
	}
	h := &sidebarRoutes{auth: a, store: sidebar.New(d.DB), cat: d.Catalog, db: d.DB, live: sidebar.NewLive()}
	if d.Chat != nil && d.Ctx != nil {
		go followBus(d.Ctx, d.Chat.Bus, h.live.Run)
	}
	mux.Handle("GET /api/sidebar", a.RequireUser(http.HandlerFunc(h.state)))
	mux.Handle("PUT /api/sidebar/nest", a.RequireUser(http.HandlerFunc(h.nest)))
	mux.Handle("DELETE /api/sidebar/nest/{provider}/{id}", a.RequireUser(http.HandlerFunc(h.unnest)))
	mux.Handle("PUT /api/sidebar/color", a.RequireUser(http.HandlerFunc(h.color)))
	mux.Handle("GET /api/sidebar/live", a.RequireUser(http.HandlerFunc(h.running)))
}

// sidebarState is what GET /api/sidebar answers.
type sidebarState struct {
	Nests     []sidebar.Nest    `json:"nests"`
	Colors    map[string]string `json:"colors"`
	Worktrees map[string]string `json:"worktrees"`
	// Favourites are the favourite sessions with their folder, for the Favourites tab.
	Favourites []sidebar.Favourite `json:"favourites"`
}

func (h *sidebarRoutes) state(w http.ResponseWriter, r *http.Request) {
	nests, err := h.store.Nests(r.Context())
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not read the nested sessions")
		return
	}
	colors, err := h.store.ProjectColors(r.Context())
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not read the colours")
		return
	}
	favs, err := h.store.Favourites(r.Context())
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not read the favourites")
		return
	}
	out := sidebarState{Nests: nests, Colors: colors, Worktrees: map[string]string{}, Favourites: favs}
	if h.cat != nil {
		if list, err := h.cat.Projects(r.Context()); err == nil {
			paths := make([]string, 0, len(list))
			for _, p := range list {
				paths = append(paths, p.Path)
			}
			out.Worktrees = sidebar.Worktrees(paths)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// running answers the sessions whose CLI runs in GodCLI now, with what each does.
func (h *sidebarRoutes) running(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"sessions": h.live.Snapshot(r.Context(), h.db)})
}

func (h *sidebarRoutes) nest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider  string      `json:"provider"`
		SessionID string      `json:"sessionId"`
		Parent    sidebar.Ref `json:"parent"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	err := h.store.SetParent(r.Context(), sidebar.Ref{Provider: body.Provider, ID: body.SessionID}, body.Parent)
	switch {
	case errors.Is(err, sidebar.ErrNotFound):
		writeCoded(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
	case errors.Is(err, sidebar.ErrSelf), errors.Is(err, sidebar.ErrCycle):
		writeCoded(w, http.StatusConflict, "NEST_CYCLE", "a session cannot go under itself or under a session nested in it")
	case errors.Is(err, sidebar.ErrTooDeep):
		writeCoded(w, http.StatusConflict, "NEST_TOO_DEEP", "sessions nest 8 levels deep at most")
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not nest the session")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *sidebarRoutes) unnest(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Unnest(r.Context(), sidebar.Ref{Provider: r.PathValue("provider"), ID: r.PathValue("id")}); err != nil {
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not change the session")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (h *sidebarRoutes) color(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		Color string `json:"color"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	err := h.store.SetColor(r.Context(), body.Path, body.Color)
	switch {
	case errors.Is(err, sidebar.ErrBadColor):
		writeCoded(w, http.StatusBadRequest, "BAD_COLOR", "unknown colour")
	case errors.Is(err, sidebar.ErrNotFound):
		writeCoded(w, http.StatusBadRequest, "PATH_REQUIRED", "path is required")
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not change the colour")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}
