package catalog

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// MaxTitleChars is how long a custom title or project name may be.
const MaxTitleChars = 200

// maxArchivedSessions bounds the archived sessions listed.
const maxArchivedSessions = 500

// ProjectPatch is what a PATCH of a project changes; nil fields stay as they are.
type ProjectPatch struct {
	Name     *string
	Pinned   *bool
	Archived *bool
}

// SessionPatch is what a PATCH of a session changes; nil fields stay as they are.
type SessionPatch struct {
	Title    *string
	Pinned   *bool
	Archived *bool
}

// Archive is what the trash lists; KeepDays is how long an item stays there.
type Archive struct {
	Projects []Project `json:"projects"`
	Sessions []Session `json:"sessions"`
	KeepDays int       `json:"keepDays"`
}

// cleanTitle keeps one line of at most MaxTitleChars characters.
func cleanTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxTitleChars {
		s = strings.TrimSpace(string(r[:MaxTitleChars]))
	}
	return s
}

// Archived lists the archived projects, and the archived sessions of every project, most recent first.
func (c *Catalog) Archived(ctx context.Context) (Archive, error) {
	out := Archive{Projects: []Project{}, KeepDays: TrashDays}
	all, err := c.projectRows(ctx, "")
	if err != nil {
		return out, err
	}
	for _, p := range all {
		if p.Archived {
			out.Projects = append(out.Projects, p)
		}
	}
	sort.SliceStable(out.Projects, func(i, j int) bool { return out.Projects[i].LastActivity > out.Projects[j].LastActivity })
	out.Sessions, err = c.querySessions(ctx, `WHERE t.subagent = 0 AND sp.archived_at IS NOT NULL
		GROUP BY t.provider, t.session_id ORDER BY MAX(t.last_ts) DESC LIMIT ?`, maxArchivedSessions)
	return out, err
}

// stamp is the SQL value of a pin or archive flag: kept when it is already set, now when it is set
// here, NULL when it is cleared.
func stamp(on bool) any {
	if on {
		return time.Now().UnixMilli()
	}
	return nil
}

// SetProject renames, pins or archives a project folder. ErrNotFound when no session ran there.
func (c *Catalog) SetProject(ctx context.Context, path string, p ProjectPatch) (Project, error) {
	rows, err := c.projectRows(ctx, path)
	if err != nil {
		return Project{}, err
	}
	if path == "" || len(rows) == 0 {
		return Project{}, ErrNotFound
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) error {
		_, err := tx.ExecContext(ctx, q, args...)
		return err
	}
	err = exec("INSERT INTO project_prefs (path) VALUES (?) ON CONFLICT DO NOTHING", path)
	if err == nil && p.Name != nil {
		err = exec("UPDATE project_prefs SET name = ? WHERE path = ?", cleanTitle(*p.Name), path)
	}
	if err == nil && p.Pinned != nil {
		v := stamp(*p.Pinned)
		err = exec("UPDATE project_prefs SET pinned_at = CASE WHEN ? IS NULL THEN NULL ELSE COALESCE(pinned_at, ?) END WHERE path = ?", v, v, path)
	}
	if err == nil && p.Archived != nil {
		v := stamp(*p.Archived)
		err = exec("UPDATE project_prefs SET archived_at = CASE WHEN ? IS NULL THEN NULL ELSE COALESCE(archived_at, ?) END WHERE path = ?", v, v, path)
	}
	if err == nil {
		err = exec("DELETE FROM project_prefs WHERE path = ? AND name = '' AND pinned_at IS NULL AND archived_at IS NULL", path)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return Project{}, err
	}
	rows, err = c.projectRows(ctx, path)
	if err != nil || len(rows) == 0 {
		return Project{}, errors.Join(err, ErrNotFound)
	}
	return rows[0], nil
}

// SetSession renames, pins or archives a session. ErrNotFound when it has no transcript.
func (c *Catalog) SetSession(ctx context.Context, provider, id string, p SessionPatch) (Session, error) {
	if _, err := c.session(ctx, provider, id); err != nil {
		return Session{}, err
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) error {
		_, err := tx.ExecContext(ctx, q, args...)
		return err
	}
	where := " WHERE provider = ? AND session_id = ?"
	err = exec("INSERT INTO session_prefs (provider, session_id) VALUES (?, ?) ON CONFLICT DO NOTHING", provider, id)
	if err == nil && p.Title != nil {
		err = exec("UPDATE session_prefs SET title = ?"+where, cleanTitle(*p.Title), provider, id)
	}
	if err == nil && p.Pinned != nil {
		v := stamp(*p.Pinned)
		err = exec("UPDATE session_prefs SET pinned_at = CASE WHEN ? IS NULL THEN NULL ELSE COALESCE(pinned_at, ?) END"+where, v, v, provider, id)
	}
	if err == nil && p.Archived != nil {
		v := stamp(*p.Archived)
		err = exec("UPDATE session_prefs SET archived_at = CASE WHEN ? IS NULL THEN NULL ELSE COALESCE(archived_at, ?) END"+where, v, v, provider, id)
	}
	if err == nil {
		err = exec("DELETE FROM session_prefs"+where+" AND title = '' AND pinned_at IS NULL AND archived_at IS NULL", provider, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return Session{}, err
	}
	if p.Title != nil {
		c.updateSearchTitle(ctx, provider, id)
	}
	return c.session(ctx, provider, id)
}

// Delete removes a session for good: its transcript files (for Claude also the folder of its
// subagents next to the transcript) and what GodCLI keeps about it. Only files inside the CLIs'
// transcript folders are touched. ErrNotFound when the session has no transcript.
func (c *Catalog) Delete(ctx context.Context, provider, id string) error {
	switch transcript.Provider(provider) {
	case transcript.ProviderClaude, transcript.ProviderCodex:
	default:
		return ErrNotFound
	}
	rows, err := c.db.QueryContext(ctx, "SELECT path FROM transcripts WHERE provider = ? AND session_id = ?", provider, id)
	if err != nil {
		return err
	}
	var paths []string
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			paths = append(paths, p)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(paths) == 0 {
		return ErrNotFound
	}
	for _, p := range paths {
		root := c.rootFor(transcript.Provider(provider), p)
		if err := removeInside(root, p, false); err != nil {
			return err
		}
		if provider == string(transcript.ProviderClaude) && filepath.Base(p) == id+".jsonl" {
			if err := removeInside(root, strings.TrimSuffix(p, ".jsonl"), true); err != nil {
				return err
			}
		}
	}
	c.idxMu.Lock()
	for _, p := range paths {
		if el, ok := c.idxByKey[p]; ok {
			c.idxLRU.Remove(el)
			delete(c.idxByKey, p)
		}
	}
	c.idxMu.Unlock()

	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, s := range []struct {
		q    string
		args []any
	}{
		{"DELETE FROM search_text WHERE rowid IN (SELECT doc_id FROM search_files WHERE provider = ? AND session_id = ?)", []any{provider, id}},
		{"DELETE FROM search_files WHERE provider = ? AND session_id = ?", []any{provider, id}},
		{"DELETE FROM transcripts WHERE provider = ? AND session_id = ?", []any{provider, id}},
		{"DELETE FROM session_prefs WHERE provider = ? AND session_id = ?", []any{provider, id}},
		{"DELETE FROM session_links WHERE (from_provider = ? AND from_id = ?) OR (to_provider = ? AND to_id = ?)", []any{provider, id, provider, id}},
	} {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// removeInside deletes path (a regular file, or with dir a folder and what it holds) only when it
// lies inside root once both are cleaned and their links resolved. A missing path, or one that is
// a link, is left alone without an error.
func removeInside(root, path string, dir bool) error {
	if root == "" || !inside(root, path) {
		return nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeType&^fs.ModeDir != 0 || info.IsDir() != dir {
		return nil // a link, a junction or something else than expected
	}
	realRoot, err1 := filepath.EvalSymlinks(root)
	realPath, err2 := filepath.EvalSymlinks(path)
	if err1 != nil || err2 != nil || !inside(realRoot, realPath) {
		return nil
	}
	if dir {
		return os.RemoveAll(path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// inside reports whether path lies strictly inside root.
func inside(root, path string) bool {
	r, err1 := filepath.Abs(filepath.Clean(root))
	p, err2 := filepath.Abs(filepath.Clean(path))
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(r, p)
	if err != nil || rel == "." || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
