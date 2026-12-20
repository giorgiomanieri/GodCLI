package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AddProject makes a folder a project even before any session ran in it.
// The folder must exist; the path is kept absolute and clean.
func (c *Catalog) AddProject(ctx context.Context, path string) (Project, error) {
	if path == "" || !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return Project{}, errors.New("the folder must be an absolute local path")
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return Project{}, errors.New("the folder does not exist")
	}
	if _, err := c.db.ExecContext(ctx, "INSERT INTO more_added_projects (path, added_at) VALUES (?, ?) ON CONFLICT DO NOTHING", path, time.Now().UnixMilli()); err != nil {
		return Project{}, err
	}
	rows, err := c.projectRows(ctx, path)
	if err != nil || len(rows) == 0 {
		return Project{}, errors.Join(err, ErrNotFound)
	}
	return rows[0], nil
}

// addedProjects are the folders added by hand that no transcript names, as projects
// with no sessions (only path when it is not empty).
func (c *Catalog) addedProjects(ctx context.Context, path string, have map[string]bool) ([]Project, error) {
	q := `SELECT a.path, a.added_at, COALESCE(pp.name, ''), COALESCE(pp.pinned_at, 0), COALESCE(pp.archived_at, 0)
		FROM more_added_projects a LEFT JOIN project_prefs pp ON pp.path = a.path`
	var args []any
	if path != "" {
		q += " WHERE a.path = ?"
		args = append(args, path)
	}
	rows, err := c.db.QueryContext(ctx, q, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		var added int64
		if err := rows.Scan(&p.Path, &added, &p.CustomName, &p.pinnedAt, &p.TrashedAt); err != nil {
			return nil, err
		}
		if have[p.Path] {
			continue
		}
		p.Pinned = p.pinnedAt != 0
		p.Archived = p.TrashedAt != 0
		p.added = true
		p.Name = p.CustomName
		if p.Name == "" {
			p.Name = filepath.Base(p.Path)
		}
		p.LastActivity = time.UnixMilli(added).UTC().Format(time.RFC3339)
		out = append(out, p)
	}
	return out, rows.Err()
}
