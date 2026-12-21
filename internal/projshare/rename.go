package projshare

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Renaming a project's folder: the folder is renamed on disk, then everything that names it
// follows: Claude's transcript folders (<account>/projects/<encoded cwd>) move to the new name,
// the paths inside Claude and Codex transcripts are rewritten, and GodCLI's own tables (name,
// favourite, colour, sharing, queued messages…) move to the new path. System folders (drive
// roots, Windows, Program Files, the home folder and its known folders, cloud roots) are refused.

var (
	// ErrSystemFolder: the folder is a system folder and keeps its name.
	ErrSystemFolder = errors.New("system folder")
	// ErrFolderExists: a folder with the new name is already there.
	ErrFolderExists = errors.New("a folder with that name already exists")
	// ErrFolderBusy: the folder is in use (a program or a session works in it).
	ErrFolderBusy = errors.New("the folder is in use")
	// ErrBadFolderName: an empty name or one with characters a folder name cannot hold.
	ErrBadFolderName = errors.New("invalid folder name")
)

var encodeCwd = regexp.MustCompile(`[^A-Za-z0-9]`)

// pathTables are the GodCLI tables that name a folder, and the column.
var pathTables = [][2]string{
	{"project_prefs", "path"}, {"sidebar_project_colors", "path"}, {"more_added_projects", "path"},
	{"share_projects", "path"}, {"share_sessions", "project"}, {"more_provider_sessions", "cwd"},
	{"extras_queue", "cwd"}, {"extras_scheduled", "cwd"}, {"transcripts", "cwd"},
}

// IsSystemFolder reports a folder whose name must not change.
func IsSystemFolder(dir string) bool {
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	if parent == dir || dir == "." || dir == "/" {
		return true // a drive root
	}
	home, _ := os.UserHomeDir()
	if home != "" && (strings.EqualFold(dir, home) || strings.EqualFold(dir, filepath.Dir(home))) {
		return true
	}
	if home != "" && strings.EqualFold(parent, home) {
		switch strings.ToLower(filepath.Base(dir)) {
		case "desktop", "documents", "downloads", "pictures", "music", "videos", "appdata", "onedrive",
			"dropbox", "google drive", "icloud drive", "icloudrive", "box", "favorites", "links", "saved games",
			"contacts", "searches", "3d objects", ".claude", ".codex", ".godcli", ".config":
			return true
		}
		if strings.HasPrefix(strings.ToLower(filepath.Base(dir)), "onedrive") {
			return true
		}
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "LOCALAPPDATA", "APPDATA"} {
			if v := os.Getenv(env); v != "" && (strings.EqualFold(dir, v) || isUnder(dir, v)) {
				return true
			}
		}
	}
	for _, sys := range []string{"/usr", "/bin", "/etc", "/System", "/Applications", "/Library", "/opt", "/var"} {
		if runtime.GOOS != "windows" && (dir == sys || isUnder(dir, sys)) {
			return true
		}
	}
	return false
}

func isUnder(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}

// validFolderName checks a new folder name.
func validFolderName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `<>:"/\|?*`) || strings.TrimRight(name, ". ") != name {
		return false
	}
	for _, r := range name {
		if r < 32 {
			return false
		}
	}
	return true
}

// RenameFolder gives the folder dir the name name, beside it, and moves what names it. It answers
// the new path.
func RenameFolder(ctx context.Context, db *sql.DB, dir, name string) (string, error) {
	dir = filepath.Clean(dir)
	name = strings.TrimSpace(name)
	if !validFolderName(name) {
		return "", ErrBadFolderName
	}
	if IsSystemFolder(dir) {
		return "", ErrSystemFolder
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fs.ErrNotExist
	}
	to := filepath.Join(filepath.Dir(dir), name)
	if to == dir {
		return dir, nil
	}
	if _, err := os.Stat(to); err == nil && !strings.EqualFold(to, dir) {
		return "", ErrFolderExists
	}
	if err := os.Rename(dir, to); err != nil {
		if errors.Is(err, fs.ErrPermission) || strings.Contains(strings.ToLower(err.Error()), "used by another process") || strings.Contains(err.Error(), "Access is denied") {
			return "", ErrFolderBusy
		}
		return "", err
	}
	moveTranscripts(ctx, db, dir, to)
	movePaths(ctx, db, dir, to)
	return to, nil
}

// underOrSame is the SQL condition for a column holding dir or a path inside it.
func underOrSame(col string) string {
	return "(" + col + " = ?1 COLLATE NOCASE OR " + col + " LIKE ?2 ESCAPE '!')"
}

func likePrefix(dir string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return r.Replace(dir) + string(filepath.Separator) + "%"
}

func rebase(p, from, to string) string {
	if strings.EqualFold(p, from) {
		return to
	}
	return to + p[len(from):]
}

// moveTranscripts moves the Claude transcript folders of from and the folders inside it, and
// rewrites the paths in every Claude and Codex transcript of those folders.
func moveTranscripts(ctx context.Context, db *sql.DB, from, to string) {
	rows, err := db.QueryContext(ctx, "SELECT path, provider, cwd FROM transcripts WHERE "+underOrSame("cwd"), from, likePrefix(from))
	if err != nil {
		return
	}
	type tr struct{ path, provider, cwd string }
	var list []tr
	for rows.Next() {
		var x tr
		if rows.Scan(&x.path, &x.provider, &x.cwd) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	moved := map[string]string{} // Claude folder -> its new place
	for _, x := range list {
		newCwd := rebase(x.cwd, from, to)
		newPath := x.path
		if x.provider == "claude" {
			oldDir := filepath.Dir(x.path)
			if strings.EqualFold(filepath.Base(oldDir), encodeCwd.ReplaceAllString(x.cwd, "-")) {
				nd, ok := moved[oldDir]
				if !ok {
					nd = filepath.Join(filepath.Dir(oldDir), encodeCwd.ReplaceAllString(newCwd, "-"))
					if mergeDir(oldDir, nd) == nil {
						rewriteTree(nd, from, to)
					} else {
						nd = oldDir
					}
					moved[oldDir] = nd
				}
				newPath = filepath.Join(nd, filepath.Base(x.path))
			}
		} else {
			rewriteFile(x.path, from, to)
		}
		_, _ = db.ExecContext(ctx, "UPDATE OR REPLACE transcripts SET path = ?, cwd = ?, mtime_ns = 0 WHERE path = ?", newPath, newCwd, x.path)
		if newPath != x.path {
			_, _ = db.ExecContext(ctx, "DELETE FROM search_files WHERE path = ?", x.path)
		}
	}
}

// mergeDir moves the folder from to to; when to exists, the entries of from go into it.
func mergeDir(from, to string) error {
	if _, err := os.Stat(to); err != nil {
		return os.Rename(from, to)
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		dst := filepath.Join(to, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		_ = os.Rename(filepath.Join(from, e.Name()), dst)
	}
	_ = os.Remove(from)
	return nil
}

func rewriteTree(root, from, to string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".jsonl") {
			rewriteFile(p, from, to)
		}
		return nil
	})
}

func rewriteFile(p, from, to string) {
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	if out := replacePath(data, from, to); string(out) != string(data) {
		tmp := p + ".godcli-tmp"
		if os.WriteFile(tmp, out, 0o600) == nil {
			if os.Rename(tmp, p) != nil {
				_ = os.Remove(tmp)
			}
		}
	}
}

// movePaths moves GodCLI's rows that name from (or a folder inside it) to to.
func movePaths(ctx context.Context, db *sql.DB, from, to string) {
	for _, tc := range pathTables {
		if tc[0] == "transcripts" {
			continue
		}
		q := "UPDATE OR REPLACE " + tc[0] + " SET " + tc[1] + " = ?3 || substr(" + tc[1] + ", ?4) WHERE " + underOrSame(tc[1])
		_, _ = db.ExecContext(ctx, q, from, likePrefix(from), to, len(from)+1)
	}
	// The name the person gave the project is now the folder's own.
	_, _ = db.ExecContext(ctx, "UPDATE project_prefs SET name = '' WHERE path = ? COLLATE NOCASE", to)
}
