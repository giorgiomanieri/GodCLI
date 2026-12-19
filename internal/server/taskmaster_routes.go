package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/giorgiomanieri/godcli/internal/taskmaster"
	"github.com/giorgiomanieri/godcli/internal/workspace"
)

// registerTaskmaster registers the routes of the TaskMaster block (tasks board of a project).
func registerTaskmaster(mux *http.ServeMux, a *authRoutes, d Deps) {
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
	ctx := d.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	scratch := filepath.Join(d.DataDir, "taskmaster")
	if d.DataDir == "" {
		scratch = filepath.Join(os.TempDir(), "godcli-taskmaster")
	}
	(&taskmasterRoutes{auth: a, ws: workspace.New(roots), svc: taskmaster.New(ctx, scratch)}).register(mux)
}

// TaskmasterLocalOnly are the TaskMaster routes a phone may not use: they run
// the CLI or write a PRD (see docs/TASKMASTER.md). The gate answers them 404.
var TaskmasterLocalOnly = []string{"/api/taskmaster/init", "/api/taskmaster/parse-prd", "/api/taskmaster/prd"}

func init() { internalPaths = append(internalPaths, TaskmasterLocalOnly...) }

type taskmasterRoutes struct {
	auth *authRoutes
	ws   *workspace.Service
	svc  *taskmaster.Service
}

func (tr *taskmasterRoutes) register(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, tr.auth.RequireUser(fn)) }
	local := func(pattern string, fn http.HandlerFunc) { h(pattern, tmLocalOnly(fn)) }
	h("GET /api/taskmaster/status", tr.status)
	h("GET /api/taskmaster/tasks", tr.tasks)
	h("PATCH /api/taskmaster/tasks/{id}", tr.update)
	local("POST /api/taskmaster/tasks", tr.create)
	h("GET /api/taskmaster/job", tr.job)
	local("GET /api/taskmaster/prd", tr.readPRD)
	local("PUT /api/taskmaster/prd", tr.writePRD)
	local("POST /api/taskmaster/init", tr.init)
	local("POST /api/taskmaster/parse-prd", tr.parsePRD)
}

func tmLocalOnly(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			writeCoded(w, http.StatusForbidden, "LOCAL_ONLY", "Only from the computer.")
			return
		}
		fn(w, r)
	}
}

func (tr *taskmasterRoutes) fail(w http.ResponseWriter, err error) {
	if e, ok := taskmaster.AsError(err); ok {
		writeCoded(w, e.Status, e.Code, e.Message)
		return
	}
	switch {
	case errors.Is(err, workspace.ErrRootNotAllowed):
		writeCoded(w, http.StatusForbidden, "ROOT_NOT_ALLOWED", err.Error())
	case errors.Is(err, workspace.ErrNotFound), errors.Is(err, os.ErrNotExist):
		writeCoded(w, http.StatusNotFound, "PATH_NOT_FOUND", "file or folder not found")
	default:
		writeCoded(w, http.StatusInternalServerError, "TASKMASTER_FAILED", "The operation did not succeed.")
	}
}

func (tr *taskmasterRoutes) root(w http.ResponseWriter, r *http.Request, raw string) (string, bool) {
	root, err := tr.ws.Root(r.Context(), raw)
	if err != nil {
		tr.fail(w, err)
		return "", false
	}
	return root, true
}

func (tr *taskmasterRoutes) status(w http.ResponseWriter, r *http.Request) {
	root, ok := tr.root(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	st, err := tr.svc.Status(root, !fromTunnel(r))
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installed": st.Installed, "version": st.Version, "initialized": st.Initialized, "hasTasks": st.HasTasks,
		"tasksVersion": st.TasksVersion, "prds": st.PRDs, "job": st.Job, "installCommand": st.InstallCommand,
		"docsUrl": st.DocsURL, "local": !fromTunnel(r),
	})
}

// tasks is the board; with since= equal to the file's version it answers only {unchanged, version}.
func (tr *taskmasterRoutes) tasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	root, ok := tr.root(w, r, q.Get("root"))
	if !ok {
		return
	}
	if since := q.Get("since"); since != "" {
		if v := tr.svc.TasksVersion(root); v == since {
			writeJSON(w, http.StatusOK, map[string]any{"unchanged": true, "version": v})
			return
		}
	}
	b, err := tr.svc.Board(root, q.Get("tag"))
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (tr *taskmasterRoutes) update(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root string `json:"root"`
		Tag  string `json:"tag"`
		taskmaster.Patch
	}
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	root, ok := tr.root(w, r, body.Root)
	if !ok {
		return
	}
	// A phone moves tasks between columns; editing them is done on the computer.
	if fromTunnel(r) && !body.Patch.OnlyStatus() {
		writeCoded(w, http.StatusForbidden, "LOCAL_ONLY", "Only the status can be changed from a phone.")
		return
	}
	b, err := tr.svc.Update(root, body.Tag, r.PathValue("id"), body.Patch)
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (tr *taskmasterRoutes) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root string `json:"root"`
		Tag  string `json:"tag"`
		taskmaster.NewTask
	}
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	root, ok := tr.root(w, r, body.Root)
	if !ok {
		return
	}
	b, id, err := tr.svc.Create(root, body.Tag, body.NewTask)
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"created": id, "board": b})
}

func (tr *taskmasterRoutes) job(w http.ResponseWriter, r *http.Request) {
	root, ok := tr.root(w, r, r.URL.Query().Get("root"))
	if !ok {
		return
	}
	j, found := tr.svc.Job(root)
	if !found {
		writeJSON(w, http.StatusOK, map[string]any{"job": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": j})
}

func (tr *taskmasterRoutes) readPRD(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	root, ok := tr.root(w, r, q.Get("root"))
	if !ok {
		return
	}
	text, err := tr.svc.ReadPRD(root, q.Get("name"))
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": q.Get("name"), "content": text})
}

func (tr *taskmasterRoutes) writePRD(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root    string `json:"root"`
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if !readJSON(w, r, &body, 2<<20) {
		return
	}
	root, ok := tr.root(w, r, body.Root)
	if !ok {
		return
	}
	f, err := tr.svc.WritePRD(root, body.Name, body.Content)
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (tr *taskmasterRoutes) init(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root string `json:"root"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	root, ok := tr.root(w, r, body.Root)
	if !ok {
		return
	}
	j, err := tr.svc.Init(root)
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": j})
}

func (tr *taskmasterRoutes) parsePRD(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root string `json:"root"`
		taskmaster.ParseOptions
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	root, ok := tr.root(w, r, body.Root)
	if !ok {
		return
	}
	j, err := tr.svc.ParsePRD(root, body.ParseOptions)
	if err != nil {
		tr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": j})
}
