package server

import (
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
)

// ImportLocalOnly are the import routes, used only from this computer: the gate keeps them
// from the tunnel (and the handlers answer an empty 404 to a request marked as from it).
var ImportLocalOnly = []string{"/api/import"}

func init() { internalPaths = append(internalPaths, ImportLocalOnly...) }

// claudeImportSources lists the Claude folders whose instructions and memories can come into
// the active account. Only from this computer.
func (r *agentCfgRoutes) claudeImportSources(w http.ResponseWriter, req *http.Request) {
	if fromTunnel(req) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	to, sources := r.svc.ClaudeImportSources(req.Context())
	writeJSON(w, http.StatusOK, map[string]any{"to": to, "sources": sources})
}

// claudeImport counts (apply false) or brings the chosen categories of one Claude folder.
func (r *agentCfgRoutes) claudeImport(w http.ResponseWriter, req *http.Request) {
	if fromTunnel(req) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var body struct {
		From       string   `json:"from"`
		Categories []string `json:"categories"`
		Apply      bool     `json:"apply"`
	}
	if !readJSON(w, req, &body, 16<<10) {
		return
	}
	rep, err := r.svc.ClaudeImport(req.Context(), body.From, body.Categories, body.Apply)
	switch {
	case errors.Is(err, agentcfg.ErrUnknownAccount):
		writeCoded(w, http.StatusNotFound, "ACCOUNT_NOT_FOUND", "No Claude account has that folder.")
	case errors.Is(err, agentcfg.ErrSameAccount):
		writeCoded(w, http.StatusBadRequest, "SAME_ACCOUNT", "That folder is the active account.")
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "IMPORT_FAILED", err.Error())
	default:
		writeJSON(w, http.StatusOK, rep)
	}
}
