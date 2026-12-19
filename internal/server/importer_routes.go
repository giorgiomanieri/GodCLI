package server

import (
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/importer"
)

// ImporterLocalOnly are the routes of the import block, used only from this
// computer: through the tunnel they answer an empty 404 (docs/IMPORT.md).
var ImporterLocalOnly = []string{"/api/import"}

func init() { internalPaths = append(internalPaths, ImporterLocalOnly...) }

// importerRoutes bring data from CodeCLI and CloudCLI (docs/IMPORT.md).
type importerRoutes struct {
	auth *authRoutes
	svc  *importer.Service
}

// registerImporter registers the routes of the import block (data from CodeCLI and CloudCLI).
func registerImporter(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.DB == nil || d.DataDir == "" {
		return
	}
	(&importerRoutes{auth: a, svc: importer.New(d.DB, d.DataDir)}).register(mux)
}

func (h *importerRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/import/sources", h.local(h.sources))
	mux.Handle("POST /api/import/preview", h.local(h.preview))
	mux.Handle("POST /api/import", h.local(h.apply))
}

// local answers an empty 404 to what comes through the tunnel, also if the gate let it by.
func (h *importerRoutes) local(next http.HandlerFunc) http.Handler {
	inner := h.auth.RequireUser(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

func (h *importerRoutes) sources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sources": h.svc.Detect(), "categories": importer.Categories})
}

func (h *importerRoutes) preview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	u, _ := UserFrom(r.Context())
	rep, err := h.svc.Preview(r.Context(), u.ID, body.Path)
	if err != nil {
		writeImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (h *importerRoutes) apply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path       string   `json:"path"`
		Categories []string `json:"categories"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	u, _ := UserFrom(r.Context())
	rep, err := h.svc.Import(r.Context(), u.ID, body.Path, body.Categories)
	if err != nil {
		writeImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func writeImportError(w http.ResponseWriter, err error) {
	for _, e := range []struct {
		err    error
		status int
		code   string
	}{
		{importer.ErrPath, http.StatusBadRequest, "PATH_INVALID"},
		{importer.ErrOwnData, http.StatusBadRequest, "SOURCE_IS_GODCLI"},
		{importer.ErrNotFound, http.StatusNotFound, "SOURCE_NOT_FOUND"},
		{importer.ErrInvalid, http.StatusBadRequest, "SOURCE_INVALID"},
		{importer.ErrTooLarge, http.StatusRequestEntityTooLarge, "SOURCE_TOO_LARGE"},
		{importer.ErrUnreadable, http.StatusUnprocessableEntity, "SOURCE_UNREADABLE"},
		{importer.ErrBusy, http.StatusConflict, "IMPORT_BUSY"},
		{importer.ErrCategory, http.StatusBadRequest, "CATEGORY_INVALID"},
	} {
		if errors.Is(err, e.err) {
			writeCoded(w, e.status, e.code, e.err.Error())
			return
		}
	}
	writeError(w, http.StatusInternalServerError, "import failed")
}
