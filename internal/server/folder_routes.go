package server

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// maxFolders bounds the subfolders listed for one folder.
const maxFolders = 500

type folderEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type folderList struct {
	Path   string        `json:"path"`
	Parent string        `json:"parent,omitempty"`
	Home   string        `json:"home"`
	Roots  []folderEntry `json:"roots,omitempty"`
	// Clouds are the sync folders of Dropbox, OneDrive, Google Drive and the like.
	Clouds []cloudEntry  `json:"clouds,omitempty"`
	Dirs   []folderEntry `json:"dirs"`
	// Branch is the git branch the folder is on, when it is inside a repository.
	Branch string `json:"branch,omitempty"`
}

// folders lists the subfolders of path (the home folder when empty), so a new
// session can start in a folder no session used yet.
func (c *catalogRoutes) folders(w http.ResponseWriter, r *http.Request) {
	home, _ := os.UserHomeDir()
	p := strings.TrimSpace(r.URL.Query().Get("path"))
	if p == "" {
		p = home
	}
	if !filepath.IsAbs(p) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		writeCoded(w, http.StatusBadRequest, "INVALID_PATH", "The folder must be an absolute local path.")
		return
	}
	p = filepath.Clean(p)
	entries, err := os.ReadDir(p)
	if err != nil {
		writeCoded(w, http.StatusNotFound, "FOLDER_NOT_FOUND", "The folder cannot be read.")
		return
	}
	out := folderList{Path: p, Home: home, Roots: driveRoots(), Clouds: cloudFolders(), Dirs: []folderEntry{}, Branch: gitBranch(p)}
	if parent := filepath.Dir(p); parent != p {
		out.Parent = parent
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		full := filepath.Join(p, name)
		if !e.IsDir() {
			// A link to a folder counts too.
			if e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if info, err := os.Stat(full); err != nil || !info.IsDir() {
				continue
			}
		}
		out.Dirs = append(out.Dirs, folderEntry{Name: name, Path: full})
		if len(out.Dirs) == maxFolders {
			break
		}
	}
	sort.Slice(out.Dirs, func(i, j int) bool { return strings.ToLower(out.Dirs[i].Name) < strings.ToLower(out.Dirs[j].Name) })
	writeJSON(w, http.StatusOK, out)
}

// driveRoots are the drives of a Windows computer.
func driveRoots() []folderEntry {
	if runtime.GOOS != "windows" {
		return nil
	}
	var out []folderEntry
	for c := 'C'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if _, err := os.Stat(root); err == nil {
			out = append(out, folderEntry{Name: string(c) + ":", Path: root})
		}
	}
	return out
}

// gitBranch is the branch of the repository holding dir ("" outside one, or on a detached HEAD).
func gitBranch(dir string) string {
	for d := dir; ; {
		dotgit := filepath.Join(d, ".git")
		if info, err := os.Stat(dotgit); err == nil {
			gitDir := dotgit
			if !info.IsDir() {
				// A worktree or submodule: ".git" is a file naming the real folder.
				b, err := os.ReadFile(dotgit)
				if err != nil {
					return ""
				}
				g := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
				if !filepath.IsAbs(g) {
					g = filepath.Join(d, g)
				}
				gitDir = g
			}
			head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
			if err != nil {
				return ""
			}
			ref := strings.TrimSpace(string(head))
			if !strings.HasPrefix(ref, "ref: refs/heads/") {
				return "" // detached HEAD
			}
			return strings.TrimPrefix(ref, "ref: refs/heads/")
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// invalidFolderName holds what Windows refuses in a file name.
const invalidFolderName = `<>:"/\|?*`

// newFolder makes a folder inside parent, for a project that does not exist yet.
func (c *catalogRoutes) newFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || name == "." || name == ".." || len(name) > 200 || strings.ContainsAny(name, invalidFolderName) ||
		strings.HasSuffix(name, ".") || strings.IndexFunc(name, func(r rune) bool { return r < 32 }) >= 0 {
		writeCoded(w, http.StatusBadRequest, "INVALID_NAME", "The name cannot be used for a folder.")
		return
	}
	parent := strings.TrimSpace(body.Parent)
	if !filepath.IsAbs(parent) || strings.HasPrefix(parent, `\\`) || strings.HasPrefix(parent, "//") {
		writeCoded(w, http.StatusBadRequest, "INVALID_PATH", "The folder must be an absolute local path.")
		return
	}
	parent = filepath.Clean(parent)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		writeCoded(w, http.StatusNotFound, "FOLDER_NOT_FOUND", "The folder cannot be read.")
		return
	}
	full := filepath.Join(parent, name)
	if err := os.Mkdir(full, 0o755); err != nil {
		if os.IsExist(err) {
			writeCoded(w, http.StatusConflict, "FOLDER_EXISTS", "A folder with this name is already there.")
			return
		}
		writeCoded(w, http.StatusBadRequest, "CREATE_FAILED", "The folder could not be made.")
		return
	}
	writeJSON(w, http.StatusOK, folderEntry{Name: name, Path: full})
}

// addProject makes a folder a project, before any session ran in it.
func (c *catalogRoutes) addProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	p, err := c.cat.AddProject(r.Context(), strings.TrimSpace(body.Path))
	if err != nil {
		writeCoded(w, http.StatusBadRequest, "INVALID_PATH", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}
