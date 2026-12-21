package server

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/projshare"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
)

// shareRoutes: a project's conversations kept in its folder, shared through a cloud folder (docs/SHARE.md).
type shareRoutes struct {
	svc *projshare.Service
}

// registerShare wires project sharing; its rounds run while d.Ctx lives.
func registerShare(mux *http.ServeMux, a *authRoutes, d Deps, acc *agentcfg.Service) {
	if d.Catalog == nil || d.DB == nil {
		return
	}
	host, _ := os.Hostname()
	svc := &projshare.Service{DB: d.DB, AssetsDir: d.AssetsDir, Cat: d.Catalog, Side: sidebar.New(d.DB), Machine: host,
		ClaudeProjects: func(ctx context.Context) string {
			if dir := acc.Active(ctx, "claude").Dir; dir != "" {
				return filepath.Join(dir, "projects")
			}
			return ""
		},
		CodexSessions: func(ctx context.Context) string {
			if dir := acc.Active(ctx, "codex").Dir; dir != "" {
				return filepath.Join(dir, "sessions")
			}
			return ""
		},
	}
	svc.AgentDirs = func() map[string]string {
		return map[string]string{"claude": acc.Profiles("claude")[0].Dir, "codex": acc.Profiles("codex")[0].Dir}
	}
	if d.Chat != nil {
		svc.Running = func(provider, id string) bool { return d.Chat.TerminalOf(provider, id) != "" }
		svc.Busy = d.Chat.Busy
	}
	r := &shareRoutes{svc: svc}
	h := func(f http.HandlerFunc) http.Handler { return a.RequireUser(f) }
	mux.Handle("GET /api/share", h(r.overview))
	mux.Handle("PUT /api/share", h(r.setCloudRoot))
	mux.Handle("GET /api/projects/share", h(r.project))
	mux.Handle("PUT /api/projects/share", h(r.setProject))
	mux.Handle("POST /api/projects/share/sync", h(r.sync))
	mux.Handle("PUT /api/projects/share/assets", h(r.setAssets))
	mux.Handle("POST /api/projects/share/asset", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct{ Project, Name string }
		if !readJSON(w, req, &body, 16<<10) {
			return
		}
		if !svc.Enabled(req.Context(), body.Project) {
			writeCoded(w, http.StatusBadRequest, "NOT_SHARED", "The project is not shared.")
			return
		}
		if err := svc.ShareAsset(body.Project, body.Name); err != nil {
			writeCoded(w, http.StatusBadRequest, "BAD_ASSET", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))
	mux.Handle("POST /api/projects/rename-folder", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct{ Path, Name string }
		if !readJSON(w, req, &body, 16<<10) {
			return
		}
		to, err := projshare.RenameFolder(req.Context(), d.DB, body.Path, body.Name)
		switch {
		case errors.Is(err, projshare.ErrSystemFolder):
			writeCoded(w, http.StatusBadRequest, "SYSTEM_FOLDER", "This is a system folder: its name stays.")
		case errors.Is(err, projshare.ErrBadFolderName):
			writeCoded(w, http.StatusBadRequest, "BAD_NAME", "A folder cannot have this name.")
		case errors.Is(err, projshare.ErrFolderExists):
			writeCoded(w, http.StatusConflict, "FOLDER_EXISTS", "A folder with this name already exists.")
		case errors.Is(err, projshare.ErrFolderBusy):
			writeCoded(w, http.StatusConflict, "FOLDER_BUSY", "The folder is in use: close the sessions and programs working in it, then try again.")
		case errors.Is(err, fs.ErrNotExist):
			writeCoded(w, http.StatusNotFound, "FOLDER_NOT_FOUND", "The folder does not exist.")
		case err != nil:
			writeCoded(w, http.StatusInternalServerError, "RENAME_FAILED", err.Error())
		default:
			writeJSON(w, http.StatusOK, map[string]any{"path": to, "system": false})
		}
	})))
	mux.Handle("GET /api/projects/rename-folder", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"system": projshare.IsSystemFolder(req.URL.Query().Get("path"))})
	})))
	if d.Ctx != nil {
		go svc.Run(d.Ctx, 30*time.Second)
	}
}

type shareOverview struct {
	CloudRoot string `json:"cloudRoot"`
	ShareAll  bool   `json:"shareAll"`
	// ShareGlobal: CLAUDE.md and AGENTS.md of the agents' own folders follow the cloud folder.
	ShareGlobal bool               `json:"shareGlobal"`
	Clouds      []cloudEntry       `json:"clouds"`
	Projects    []projshare.Status `json:"projects"`
}

func (r *shareRoutes) overviewOf(ctx context.Context) shareOverview {
	out := shareOverview{CloudRoot: r.svc.CloudRoot(ctx), ShareAll: r.svc.ShareAll(ctx), ShareGlobal: r.svc.ShareGlobal(ctx), Clouds: cloudFolders(), Projects: []projshare.Status{}}
	if out.Clouds == nil {
		out.Clouds = []cloudEntry{}
	}
	for _, p := range r.svc.SharedProjects(ctx) {
		out.Projects = append(out.Projects, r.svc.Status(ctx, p))
	}
	return out
}

func (r *shareRoutes) overview(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, r.overviewOf(req.Context()))
}

func (r *shareRoutes) setCloudRoot(w http.ResponseWriter, req *http.Request) {
	var body struct {
		CloudRoot   *string `json:"cloudRoot"`
		ShareAll    *bool   `json:"shareAll"`
		ShareGlobal *bool   `json:"shareGlobal"`
	}
	if !readJSON(w, req, &body, 8<<10) {
		return
	}
	if body.CloudRoot != nil {
		if err := r.svc.SetCloudRoot(req.Context(), *body.CloudRoot); err != nil {
			writeCoded(w, http.StatusBadRequest, "INVALID_PATH", err.Error())
			return
		}
	}
	if body.ShareGlobal != nil {
		if err := r.svc.SetShareGlobal(req.Context(), *body.ShareGlobal); err != nil {
			writeCoded(w, http.StatusBadRequest, "SHARE_GLOBAL", err.Error())
			return
		}
	}
	if body.ShareAll != nil {
		if err := r.svc.SetShareAll(req.Context(), *body.ShareAll); err != nil {
			writeCoded(w, http.StatusInternalServerError, "INTERNAL", "could not save the choice")
			return
		}
	}
	writeJSON(w, http.StatusOK, r.overviewOf(req.Context()))
}

func (r *shareRoutes) project(w http.ResponseWriter, req *http.Request) {
	p := strings.TrimSpace(req.URL.Query().Get("path"))
	if !filepath.IsAbs(p) {
		writeCoded(w, http.StatusBadRequest, "INVALID_PATH", "The project must be an absolute path.")
		return
	}
	writeJSON(w, http.StatusOK, r.svc.Status(req.Context(), p))
}

func (r *shareRoutes) setProject(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Path    string `json:"path"`
		Enabled bool   `json:"enabled"`
		All     bool   `json:"all"`
	}
	if !readJSON(w, req, &body, 8<<10) {
		return
	}
	st, err := r.svc.SetEnabledCopy(req.Context(), body.Path, body.Enabled, body.All)
	var copyErr *projshare.CopyError
	switch {
	case errors.Is(err, projshare.ErrProjectRunning):
		writeCoded(w, http.StatusConflict, "PROJECT_RUNNING", "An agent of this project is still working: share the project again when it has finished.")
		return
	case errors.As(err, &copyErr):
		writeCoded(w, http.StatusInternalServerError, "COPY_FAILED", "The project could not be copied into the cloud folder: "+err.Error())
		return
	}
	if err != nil && st.Path == "" {
		writeCoded(w, http.StatusBadRequest, "INVALID_PATH", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (r *shareRoutes) setAssets(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Path   string `json:"path"`
		Always bool   `json:"always"`
	}
	if !readJSON(w, req, &body, 8<<10) {
		return
	}
	if !filepath.IsAbs(body.Path) {
		writeCoded(w, http.StatusBadRequest, "INVALID_PATH", "The project must be an absolute path.")
		return
	}
	if err := r.svc.SetAssetsAlways(req.Context(), body.Path, body.Always); err != nil {
		writeCoded(w, http.StatusBadRequest, "NOT_SHARED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, r.svc.Status(req.Context(), body.Path))
}

func (r *shareRoutes) sync(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !readJSON(w, req, &body, 8<<10) {
		return
	}
	if !filepath.IsAbs(body.Path) || !r.svc.Enabled(req.Context(), body.Path) {
		writeCoded(w, http.StatusBadRequest, "NOT_SHARED", "The project does not share its sessions.")
		return
	}
	if _, err := r.svc.SyncProject(req.Context(), body.Path); err != nil {
		writeCoded(w, http.StatusInternalServerError, "SYNC_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, r.svc.Status(req.Context(), body.Path))
}
