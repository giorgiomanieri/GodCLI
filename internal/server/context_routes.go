package server

import (
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
)

// The Contesto dialog of a project or a session: the instructions and memories its folder's
// agents read (internal/agentcfg/context.go).

const maxAttach = 10 << 20

func (r *agentCfgRoutes) contextError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agentcfg.ErrNoFolder):
		writeCoded(w, http.StatusNotFound, "FOLDER_NOT_FOUND", "The folder does not exist.")
	case errors.Is(err, agentcfg.ErrNotContext):
		writeCoded(w, http.StatusBadRequest, "NOT_CONTEXT", "That file is not part of the folder's context.")
	case errors.Is(err, agentcfg.ErrBadName):
		writeCoded(w, http.StatusBadRequest, "BAD_NAME", "Invalid file name.")
	default:
		writeCoded(w, http.StatusInternalServerError, "CONTEXT_FAILED", err.Error())
	}
}

func (r *agentCfgRoutes) folderContext(w http.ResponseWriter, req *http.Request) {
	c, err := r.svc.FolderContext(req.Context(), req.URL.Query().Get("dir"))
	if err != nil {
		r.contextError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (r *agentCfgRoutes) saveContext(w http.ResponseWriter, req *http.Request) {
	var body struct{ Dir, Path, Text string }
	if !readJSON(w, req, &body, 2<<20) {
		return
	}
	if err := r.svc.SaveContextFile(req.Context(), body.Dir, body.Path, body.Text); err != nil {
		r.contextError(w, err)
		return
	}
	r.folderContext(w, withDir(req, body.Dir))
}

func (r *agentCfgRoutes) addMemoryNote(w http.ResponseWriter, req *http.Request) {
	var body struct{ Dir, Name, Text string }
	if !readJSON(w, req, &body, 2<<20) {
		return
	}
	if _, err := r.svc.AddMemoryNote(req.Context(), body.Dir, body.Name, body.Text); err != nil {
		r.contextError(w, err)
		return
	}
	r.folderContext(w, withDir(req, body.Dir))
}

func (r *agentCfgRoutes) attachContext(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Dir, Name string
		Data      string `json:"data"` // base64
	}
	if !readJSON(w, req, &body, maxAttach*4/3+4096) {
		return
	}
	data, err := base64.StdEncoding.DecodeString(body.Data)
	if err != nil || len(data) > maxAttach {
		writeCoded(w, http.StatusBadRequest, "BAD_FILE", "The file could not be read or is larger than 10 MB.")
		return
	}
	if _, err := r.svc.AttachContextFile(req.Context(), body.Dir, body.Name, data); err != nil {
		r.contextError(w, err)
		return
	}
	r.folderContext(w, withDir(req, body.Dir))
}

func (r *agentCfgRoutes) deleteContext(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	if err := r.svc.DeleteContextFile(req.Context(), q.Get("dir"), q.Get("path")); err != nil {
		r.contextError(w, err)
		return
	}
	r.folderContext(w, req)
}

// withDir is req with ?dir= set, to answer with the folder's context after a change.
func withDir(req *http.Request, dir string) *http.Request {
	r2 := req.Clone(req.Context())
	q := r2.URL.Query()
	q.Set("dir", dir)
	r2.URL.RawQuery = q.Encode()
	return r2
}
