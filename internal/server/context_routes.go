package server

import (
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
)

// The Contesto dialog of a project or a session: the instructions and memories its folder's
// agents read (internal/agentcfg/context.go).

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

// attachContext takes the file as a form, with the folder in ?dir=.
func (r *agentCfgRoutes) attachContext(w http.ResponseWriter, req *http.Request) {
	part, err := filePart(w, req)
	if err != nil {
		writeCoded(w, http.StatusBadRequest, "BAD_FILE", "The file could not be read.")
		return
	}
	defer part.Close()
	_, err = r.svc.AttachContextFile(req.Context(), req.URL.Query().Get("dir"), part.FileName(), &limitAsset{r: part})
	if errors.Is(err, errTooBig) {
		writeCoded(w, http.StatusRequestEntityTooLarge, "BAD_FILE", err.Error())
		return
	}
	if err != nil {
		r.contextError(w, err)
		return
	}
	r.folderContext(w, req)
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
