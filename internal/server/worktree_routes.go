package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/worktrees"
)

// Removing a worktree deletes a folder: only from the computer, like deleting files.
func init() { internalPaths = append(internalPaths, "/api/worktrees/remove") }

// registerWorktrees registers the /api/worktrees routes (list, create, open, merge, remove).
func registerWorktrees(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.Catalog == nil {
		return
	}
	(&worktreeRoutes{auth: a, cat: d.Catalog, svc: worktrees.New(gitcli.Find())}).register(mux)
}

type worktreeRoutes struct {
	auth *authRoutes
	cat  *catalog.Catalog
	svc  *worktrees.Service
}

func (wr *worktreeRoutes) register(mux *http.ServeMux) {
	h := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, wr.auth.RequireUser(fn)) }
	h("GET /api/worktrees", wr.list)
	h("POST /api/worktrees/create", wr.create)
	h("POST /api/worktrees/open", wr.open)
	h("POST /api/worktrees/merge", wr.merge)
	h("POST /api/worktrees/remove", wr.remove)
}

// allProjects are the projects in the sidebar and the archived ones.
func (wr *worktreeRoutes) allProjects(ctx context.Context) []catalog.Project {
	ps, _ := wr.cat.Projects(ctx)
	if ar, err := wr.cat.Archived(ctx); err == nil {
		ps = append(ps, ar.Projects...)
	}
	return ps
}

// project is the repository folder of a request: a known project, or a worktree of one.
func (wr *worktreeRoutes) project(w http.ResponseWriter, r *http.Request, path string) (string, bool) {
	if path == "" || !filepath.IsAbs(path) {
		writeCoded(w, http.StatusBadRequest, "PROJECT_REQUIRED", "project is required")
		return "", false
	}
	path = filepath.Clean(path)
	main := sidebar.MainRepo(path)
	for _, p := range wr.allProjects(r.Context()) {
		if worktrees.SamePath(p.Path, path) || (main != "" && worktrees.SamePath(p.Path, main)) {
			return path, true
		}
	}
	writeCoded(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "unknown project")
	return "", false
}

func (wr *worktreeRoutes) fail(w http.ResponseWriter, err error) {
	if e, ok := worktrees.AsError(err); ok {
		body := map[string]any{"error": e.Message, "code": e.Code}
		if len(e.Files) > 0 {
			body["files"] = e.Files
		}
		writeJSON(w, e.Status, body)
		return
	}
	var ge *gitcli.Error
	if errors.As(err, &ge) {
		writeCoded(w, http.StatusBadRequest, "GIT_COMMAND_FAILED", ge.Message)
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

func (wr *worktreeRoutes) list(w http.ResponseWriter, r *http.Request) {
	repo, ok := wr.project(w, r, r.URL.Query().Get("project"))
	if !ok {
		return
	}
	l, err := wr.svc.List(r.Context(), repo, repo)
	if err != nil {
		wr.fail(w, err)
		return
	}
	ps := wr.allProjects(r.Context())
	for i := range l.Worktrees {
		for _, p := range ps {
			if worktrees.SamePath(p.Path, l.Worktrees[i].Path) {
				l.Worktrees[i].Project, l.Worktrees[i].ProjArchived = true, p.Archived
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, l)
}

// show makes the folder a project in the sidebar again (added, not archived).
func (wr *worktreeRoutes) show(ctx context.Context, path string) (catalog.Project, error) {
	p, err := wr.cat.AddProject(ctx, path)
	if err != nil {
		return p, err
	}
	if p.Archived {
		off := false
		return wr.cat.SetProject(ctx, p.Path, catalog.ProjectPatch{Archived: &off})
	}
	return p, nil
}

func (wr *worktreeRoutes) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Project    string `json:"project"`
		Branch     string `json:"branch"`
		BaseBranch string `json:"baseBranch"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	repo, ok := wr.project(w, r, body.Project)
	if !ok {
		return
	}
	c, err := wr.svc.Create(r.Context(), repo, body.Branch, body.BaseBranch)
	if err != nil {
		wr.fail(w, err)
		return
	}
	p, err := wr.show(r.Context(), c.Path)
	if err != nil {
		// Like CodeCLI: a worktree that cannot become a project is taken back.
		if _, rerr := wr.svc.Remove(r.Context(), repo, c.Path, true, c.CreatedBranch); rerr != nil {
			writeCoded(w, http.StatusInternalServerError, "WORKTREE_CREATE_ROLLBACK_FAILED", "the worktree was created but could not be opened nor removed: "+rerr.Error())
			return
		}
		writeCoded(w, http.StatusInternalServerError, "WORKTREE_PROJECT_RESOLVE_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"worktree": c, "project": p})
}

func (wr *worktreeRoutes) open(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Project string `json:"project"`
		Path    string `json:"path"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	repo, ok := wr.project(w, r, body.Project)
	if !ok {
		return
	}
	path, err := wr.svc.Find(r.Context(), repo, body.Path)
	if err != nil {
		wr.fail(w, err)
		return
	}
	p, err := wr.show(r.Context(), path)
	if err != nil {
		writeCoded(w, http.StatusInternalServerError, "WORKTREE_PROJECT_RESOLVE_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": p})
}

func (wr *worktreeRoutes) merge(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Project          string `json:"project"`
		Path             string `json:"path"`
		Squash           bool   `json:"squash"`
		Message          string `json:"message"`
		RemoveAfterMerge bool   `json:"removeAfterMerge"`
	}
	if !readJSON(w, r, &body, 16<<10) {
		return
	}
	repo, ok := wr.project(w, r, body.Project)
	if !ok {
		return
	}
	if body.RemoveAfterMerge && fromTunnel(r) {
		writeCoded(w, http.StatusForbidden, "LOCAL_ONLY", "Only from the computer.")
		return
	}
	m, err := wr.svc.Merge(r.Context(), repo, body.Path, worktrees.MergeOpts{Squash: body.Squash, Message: body.Message, RemoveAfter: body.RemoveAfterMerge})
	if err != nil {
		wr.fail(w, err)
		return
	}
	res := map[string]any{"merge": m}
	if m.Removed {
		res["archivedProject"] = wr.archive(r.Context(), body.Path)
	}
	writeJSON(w, http.StatusOK, res)
}

// archive hides the project of a removed worktree, when there is one; its path or "".
func (wr *worktreeRoutes) archive(ctx context.Context, path string) string {
	for _, p := range wr.allProjects(ctx) {
		if worktrees.SamePath(p.Path, path) {
			if p.Archived {
				return ""
			}
			on := true
			if _, err := wr.cat.SetProject(ctx, p.Path, catalog.ProjectPatch{Archived: &on}); err != nil {
				return ""
			}
			return p.Path
		}
	}
	return ""
}

func (wr *worktreeRoutes) remove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Project      string `json:"project"`
		Path         string `json:"path"`
		Force        bool   `json:"force"`
		DeleteBranch bool   `json:"deleteBranch"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	repo, ok := wr.project(w, r, body.Project)
	if !ok {
		return
	}
	rm, err := wr.svc.Remove(r.Context(), repo, body.Path, body.Force, body.DeleteBranch)
	if err != nil {
		wr.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"remove": rm, "archivedProject": wr.archive(r.Context(), rm.Path)})
}
