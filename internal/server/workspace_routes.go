package server

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/workspace"
)

// registerWorkspace registers the routes of the workspace block (files and git).
func registerWorkspace(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.Catalog == nil {
		return
	}
	cat := d.Catalog
	roots := func(ctx context.Context) ([]string, error) {
		ps, err := cat.Projects(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(ps))
		for _, p := range ps {
			out = append(out, p.Path)
		}
		return out, nil
	}
	(&workspaceRoutes{auth: a, ws: workspace.New(roots)}).register(mux)
}

// WorkspaceLocalOnly are the workspace routes a phone may not use through the
// tunnel: deleting files, discarding changes, pushing (see docs/WORKSPACE.md).
var WorkspaceLocalOnly = []string{"/api/workspace/delete", "/api/workspace/git/discard", "/api/workspace/git/push", "/api/workspace/git/branches/delete"}

type workspaceRoutes struct {
	auth *authRoutes
	ws   *workspace.Service
}

func (wr *workspaceRoutes) register(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, wr.auth.RequireUser(fn)) }
	local := func(pattern string, fn http.HandlerFunc) { h(pattern, wr.localOnly(fn)) }
	h("GET /api/workspace/tree", wr.tree)
	h("GET /api/workspace/file", wr.readFile)
	h("PUT /api/workspace/file", wr.writeFile)
	h("GET /api/workspace/raw", wr.raw)
	h("POST /api/workspace/create", wr.create)
	h("POST /api/workspace/rename", wr.rename)
	local("POST /api/workspace/delete", wr.delete)
	h("POST /api/workspace/upload", wr.upload)
	h("GET /api/workspace/files", wr.files)
	h("GET /api/workspace/search", wr.search)
	h("GET /api/workspace/git/status", wr.gitStatus)
	h("GET /api/workspace/git/diff", wr.gitDiff)
	h("POST /api/workspace/git/stage", wr.gitStage(true))
	h("POST /api/workspace/git/unstage", wr.gitStage(false))
	local("POST /api/workspace/git/discard", wr.gitDiscard)
	h("POST /api/workspace/git/commit", wr.gitCommit)
	h("GET /api/workspace/git/log", wr.gitLog)
	h("GET /api/workspace/git/commit", wr.gitShow)
	h("GET /api/workspace/git/branches", wr.gitBranches)
	h("POST /api/workspace/git/branches", wr.gitCreateBranch)
	local("POST /api/workspace/git/branches/delete", wr.gitDeleteBranch)
	h("POST /api/workspace/git/checkout", wr.gitCheckout)
	h("POST /api/workspace/git/fetch", wr.gitNet(wr.ws.Fetch))
	h("POST /api/workspace/git/pull", wr.gitNet(wr.ws.Pull))
	local("POST /api/workspace/git/push", wr.gitNet(wr.ws.Push))
}

// localOnly refuses a request that came through the tunnel (a phone).
func (wr *workspaceRoutes) localOnly(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			writeCoded(w, http.StatusForbidden, "LOCAL_ONLY", "Only from the computer.")
			return
		}
		fn(w, r)
	}
}

func (wr *workspaceRoutes) fail(w http.ResponseWriter, err error) {
	var ge *gitcli.Error
	switch {
	case errors.Is(err, workspace.ErrRootNotAllowed):
		writeCoded(w, http.StatusForbidden, "ROOT_NOT_ALLOWED", err.Error())
	case errors.Is(err, workspace.ErrGitDir):
		writeCoded(w, http.StatusForbidden, "GIT_DIR", err.Error())
	case errors.Is(err, workspace.ErrLocked):
		writeCoded(w, http.StatusConflict, "FILE_LOCKED", err.Error())
	case errors.Is(err, workspace.ErrBadPath):
		writeCoded(w, http.StatusBadRequest, "PATH_INVALID", err.Error())
	case errors.Is(err, workspace.ErrBadName):
		writeCoded(w, http.StatusBadRequest, "NAME_INVALID", err.Error())
	case errors.Is(err, workspace.ErrNotFound):
		writeCoded(w, http.StatusNotFound, "PATH_NOT_FOUND", err.Error())
	case errors.Is(err, workspace.ErrExists):
		writeCoded(w, http.StatusConflict, "PATH_EXISTS", err.Error())
	case errors.Is(err, workspace.ErrConflict):
		writeCoded(w, http.StatusConflict, "FILE_CHANGED", err.Error())
	case errors.Is(err, workspace.ErrTooLarge):
		writeCoded(w, http.StatusRequestEntityTooLarge, "TOO_LARGE", err.Error())
	case errors.Is(err, workspace.ErrIsDir):
		writeCoded(w, http.StatusBadRequest, "IS_FOLDER", err.Error())
	case errors.Is(err, workspace.ErrNotDir):
		writeCoded(w, http.StatusBadRequest, "NOT_FOLDER", err.Error())
	case errors.Is(err, workspace.ErrNoTrash):
		writeCoded(w, http.StatusConflict, "TRASH_UNAVAILABLE", err.Error())
	case errors.Is(err, workspace.ErrNotRepo):
		writeCoded(w, http.StatusConflict, "NOT_A_REPO", err.Error())
	case errors.Is(err, workspace.ErrBadRef):
		writeCoded(w, http.StatusBadRequest, "REF_INVALID", err.Error())
	case errors.Is(err, workspace.ErrBadMessage):
		writeCoded(w, http.StatusBadRequest, "MESSAGE_INVALID", err.Error())
	case errors.Is(err, workspace.ErrNoRemote):
		writeCoded(w, http.StatusConflict, "NO_REMOTE", err.Error())
	case errors.Is(err, gitcli.ErrMissing):
		writeCoded(w, http.StatusConflict, "GIT_MISSING", err.Error())
	case errors.As(err, &ge):
		writeCoded(w, http.StatusConflict, "GIT_FAILED", ge.Message)
	default:
		writeCoded(w, http.StatusInternalServerError, "WORKSPACE_FAILED", "The operation did not succeed.")
	}
}

// root reads the project folder from the query (?root=) and confines it.
func (wr *workspaceRoutes) root(w http.ResponseWriter, r *http.Request, raw string) (string, bool) {
	root, err := wr.ws.Root(r.Context(), raw)
	if err != nil {
		wr.fail(w, err)
		return "", false
	}
	return root, true
}

func (wr *workspaceRoutes) queryRoot(w http.ResponseWriter, r *http.Request) (string, bool) {
	return wr.root(w, r, r.URL.Query().Get("root"))
}

func (wr *workspaceRoutes) tree(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	l, err := wr.ws.List(r.Context(), root, r.URL.Query().Get("path"))
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (wr *workspaceRoutes) readFile(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	f, err := wr.ws.Read(root, r.URL.Query().Get("path"))
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (wr *workspaceRoutes) writeFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root     string `json:"root"`
		Path     string `json:"path"`
		Content  string `json:"content"`
		BaseHash string `json:"baseHash"`
		Eol      string `json:"eol"`
		Bom      bool   `json:"bom"`
		Force    bool   `json:"force"`
	}
	if !readJSON(w, r, &body, 6*workspace.MaxText) {
		return
	}
	// From a phone a file changed on disk is never overwritten: that version would be lost.
	if body.Force && fromTunnel(r) {
		writeCoded(w, http.StatusForbidden, "LOCAL_ONLY", "Overwriting a file changed on disk is done only from the computer.")
		return
	}
	root, ok := wr.root(w, r, body.Root)
	if !ok {
		return
	}
	f, err := wr.ws.Write(root, body.Path, workspace.Save{Content: body.Content, BaseHash: body.BaseHash, Eol: body.Eol, Bom: body.Bom, Force: body.Force})
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// raw serves a file as it is: pictures inline, anything else as a download.
// Never as a page of this site (no HTML, scripts in SVG do not run).
func (wr *workspaceRoutes) raw(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	f, fi, err := wr.ws.Open(root, r.URL.Query().Get("path"))
	if err != nil {
		wr.fail(w, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "no-store")
	name := fi.Name()
	ct := workspace.ImageType(name)
	if ct == "" {
		// Videos and sounds play in the chat's preview cards (http.ServeContent answers ranges).
		ct = mediaTypes[strings.ToLower(filepath.Ext(name))]
	}
	if ct != "" {
		h.Set("Content-Type", ct)
		h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	} else {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// mediaTypes are the videos and sounds the raw route serves inline, for the chat's preview cards.
var mediaTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".m4a": "audio/mp4", ".flac": "audio/flac",
}

type pathBody struct {
	Root string `json:"root"`
	Path string `json:"path"`
	Kind string `json:"kind"`
}

func (wr *workspaceRoutes) create(w http.ResponseWriter, r *http.Request) {
	var body pathBody
	if !readJSON(w, r, &body, 8192) {
		return
	}
	if body.Kind != "file" && body.Kind != "dir" {
		writeCoded(w, http.StatusBadRequest, "KIND_INVALID", "kind is file or dir")
		return
	}
	root, ok := wr.root(w, r, body.Root)
	if !ok {
		return
	}
	e, err := wr.ws.Create(root, body.Path, body.Kind == "dir")
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (wr *workspaceRoutes) rename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root string `json:"root"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	if !readJSON(w, r, &body, 16384) {
		return
	}
	root, ok := wr.root(w, r, body.Root)
	if !ok {
		return
	}
	e, err := wr.ws.Rename(root, body.From, body.To)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (wr *workspaceRoutes) delete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root      string `json:"root"`
		Path      string `json:"path"`
		Permanent bool   `json:"permanent"`
	}
	if !readJSON(w, r, &body, 8192) {
		return
	}
	root, ok := wr.root(w, r, body.Root)
	if !ok {
		return
	}
	trashed, err := wr.ws.Delete(root, body.Path, body.Permanent)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"trashed": trashed})
}

// upload: multipart field "file", into ?path= (a folder); ?overwrite=1 replaces.
func (wr *workspaceRoutes) upload(w http.ResponseWriter, r *http.Request) {
	// From a phone an upload never replaces a file: that version would be lost.
	if r.URL.Query().Get("overwrite") == "1" && fromTunnel(r) {
		writeCoded(w, http.StatusForbidden, "LOCAL_ONLY", "Replacing a file is done only from the computer.")
		return
	}
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, workspace.MaxUpload+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "multipart form expected")
		return
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			writeError(w, http.StatusBadRequest, "no file")
			return
		}
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				wr.fail(w, workspace.ErrTooLarge)
				return
			}
			writeError(w, http.StatusBadRequest, "invalid upload")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		q := r.URL.Query()
		e, err := wr.ws.Upload(root, q.Get("path"), part.FileName(), part, q.Get("overwrite") == "1")
		part.Close()
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				err = workspace.ErrTooLarge
			}
			wr.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, e)
		return
	}
}

func (wr *workspaceRoutes) files(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	l, err := wr.ws.Files(r.Context(), root)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (wr *workspaceRoutes) search(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	res, err := wr.ws.Search(r.Context(), root, workspace.Query{Text: q.Get("q"), CaseSensitive: q.Get("case") == "1", Regex: q.Get("regex") == "1"})
	if errors.Is(err, workspace.ErrBadName) {
		writeCoded(w, http.StatusBadRequest, "QUERY_INVALID", "Empty, too long or not a valid expression.")
		return
	}
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (wr *workspaceRoutes) gitStatus(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	st, err := wr.ws.Status(r.Context(), root)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (wr *workspaceRoutes) gitDiff(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	d, err := wr.ws.FileDiff(r.Context(), root, q.Get("path"), q.Get("staged") == "1", q.Get("untracked") == "1")
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type pathsBody struct {
	Root  string   `json:"root"`
	Paths []string `json:"paths"`
	All   bool     `json:"all"`
}

// afterGit answers with the fresh status after a change.
func (wr *workspaceRoutes) afterGit(w http.ResponseWriter, r *http.Request, root string, err error) {
	if err != nil {
		wr.fail(w, err)
		return
	}
	st, err := wr.ws.Status(r.Context(), root)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (wr *workspaceRoutes) gitStage(stage bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body pathsBody
		if !readJSON(w, r, &body, 1<<20) {
			return
		}
		root, ok := wr.root(w, r, body.Root)
		if !ok {
			return
		}
		var err error
		if stage {
			err = wr.ws.Stage(r.Context(), root, body.Paths, body.All)
		} else {
			err = wr.ws.Unstage(r.Context(), root, body.Paths, body.All)
		}
		wr.afterGit(w, r, root, err)
	}
}

func (wr *workspaceRoutes) gitDiscard(w http.ResponseWriter, r *http.Request) {
	var body pathsBody
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	root, ok := wr.root(w, r, body.Root)
	if !ok {
		return
	}
	wr.afterGit(w, r, root, wr.ws.Discard(r.Context(), root, body.Paths))
}

func (wr *workspaceRoutes) gitCommit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root    string `json:"root"`
		Message string `json:"message"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	root, ok := wr.root(w, r, body.Root)
	if !ok {
		return
	}
	hash, err := wr.ws.Commit(r.Context(), root, body.Message)
	if err != nil {
		wr.fail(w, err)
		return
	}
	st, err := wr.ws.Status(r.Context(), root)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commit": hash, "status": st})
}

func (wr *workspaceRoutes) gitLog(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	skip, _ := strconv.Atoi(q.Get("skip"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit == 0 {
		limit = 50
	}
	h, err := wr.ws.Log(r.Context(), root, skip, limit)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (wr *workspaceRoutes) gitShow(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	c, err := wr.ws.Show(r.Context(), root, r.URL.Query().Get("hash"))
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (wr *workspaceRoutes) gitBranches(w http.ResponseWriter, r *http.Request) {
	root, ok := wr.queryRoot(w, r)
	if !ok {
		return
	}
	b, err := wr.ws.Branches(r.Context(), root)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"branches": b})
}

type branchBody struct {
	Root   string `json:"root"`
	Name   string `json:"name"`
	From   string `json:"from"`
	Remote bool   `json:"remote"`
}

func (wr *workspaceRoutes) branchReq(w http.ResponseWriter, r *http.Request) (branchBody, string, bool) {
	var body branchBody
	if !readJSON(w, r, &body, 8192) {
		return body, "", false
	}
	body.Name = strings.TrimSpace(body.Name)
	root, ok := wr.root(w, r, body.Root)
	return body, root, ok
}

func (wr *workspaceRoutes) gitCreateBranch(w http.ResponseWriter, r *http.Request) {
	body, root, ok := wr.branchReq(w, r)
	if ok {
		wr.afterGit(w, r, root, wr.ws.CreateBranch(r.Context(), root, body.Name, strings.TrimSpace(body.From)))
	}
}

func (wr *workspaceRoutes) gitDeleteBranch(w http.ResponseWriter, r *http.Request) {
	body, root, ok := wr.branchReq(w, r)
	if ok {
		wr.afterGit(w, r, root, wr.ws.DeleteBranch(r.Context(), root, body.Name))
	}
}

func (wr *workspaceRoutes) gitCheckout(w http.ResponseWriter, r *http.Request) {
	body, root, ok := wr.branchReq(w, r)
	if ok {
		wr.afterGit(w, r, root, wr.ws.Checkout(r.Context(), root, body.Name, body.Remote))
	}
}

func (wr *workspaceRoutes) gitNet(op func(context.Context, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Root string `json:"root"`
		}
		if !readJSON(w, r, &body, 8192) {
			return
		}
		root, ok := wr.root(w, r, body.Root)
		if ok {
			wr.afterGit(w, r, root, op(r.Context(), root))
		}
	}
}
