package catalog

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

// The archive is the trash: what is put there stays TrashDays days, then goes for good (a session's
// files; a project's sessions in its folder, the folder itself is never touched).
const TrashDays = 30

// TrashKeep is how long an item stays in the trash.
const TrashKeep = TrashDays * 24 * time.Hour

func init() {
	// Items archived before the trash existed start their 30 days on the update, not from the day
	// they were archived, so nothing goes at once.
	store.Register("trash-001-restart-clock", `
		UPDATE session_prefs SET archived_at = CAST(strftime('%s','now') AS INTEGER) * 1000 WHERE archived_at IS NOT NULL;
		UPDATE project_prefs SET archived_at = CAST(strftime('%s','now') AS INTEGER) * 1000 WHERE archived_at IS NOT NULL;`)
}

func isNoTable(err error) bool { return strings.Contains(err.Error(), "no such table") }

// Purged says what a purge deleted, and what it left because it was open in a terminal or failed.
type Purged struct {
	Sessions int `json:"sessions"`
	Projects int `json:"projects"`
	Kept     int `json:"kept"`
}

// PurgeTrash deletes for good what was put in the trash before cutoff (every item with a zero
// cutoff). running tells a session open in a terminal, which is kept for a later purge.
func (c *Catalog) PurgeTrash(ctx context.Context, cutoff time.Time, running func(provider, id string) bool) (Purged, error) {
	var out Purged
	before := int64(math.MaxInt64)
	if !cutoff.IsZero() {
		before = cutoff.UnixMilli()
	}
	type key struct{ provider, id string }
	ids := func(q string, args ...any) ([]key, error) {
		rows, err := c.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ks []key
		for rows.Next() {
			var k key
			if err := rows.Scan(&k.provider, &k.id); err != nil {
				return nil, err
			}
			ks = append(ks, k)
		}
		return ks, rows.Err()
	}
	// remove deletes one session; false when it is kept.
	remove := func(k key) (bool, error) {
		if running != nil && running(k.provider, k.id) {
			return false, nil
		}
		err := c.Delete(ctx, k.provider, k.id)
		if errors.Is(err, ErrNotFound) {
			// No transcript left (or a provider that cannot be deleted): only the choice goes.
			_, err = c.db.ExecContext(ctx, "DELETE FROM session_prefs WHERE provider = ? AND session_id = ?", k.provider, k.id)
			return err == nil, err
		}
		return err == nil, err
	}
	var errs []error

	sessions, err := ids("SELECT provider, session_id FROM session_prefs WHERE archived_at IS NOT NULL AND archived_at < ?", before)
	if err != nil {
		return out, err
	}
	for _, k := range sessions {
		ok, err := remove(k)
		switch {
		case err != nil:
			errs = append(errs, err)
			out.Kept++
		case ok:
			out.Sessions++
		default:
			out.Kept++
		}
	}

	rows, err := c.db.QueryContext(ctx, "SELECT path FROM project_prefs WHERE archived_at IS NOT NULL AND archived_at < ?", before)
	if err != nil {
		return out, errors.Join(append(errs, err)...)
	}
	var paths []string
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			paths = append(paths, p)
		}
	}
	rows.Close()
	for _, path := range paths {
		inside, err := ids("SELECT DISTINCT provider, session_id FROM transcripts WHERE cwd = ? AND subagent = 0", path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		left := false
		for _, k := range inside {
			ok, err := remove(k)
			if err != nil {
				errs = append(errs, err)
			}
			if ok {
				out.Sessions++
			} else {
				left = true
			}
		}
		if left {
			out.Kept++
			continue
		}
		// The project leaves the lists: its choices, and the folder added by hand if it was one.
		if _, err := c.db.ExecContext(ctx, "DELETE FROM project_prefs WHERE path = ?", path); err != nil {
			errs = append(errs, err)
			continue
		}
		if _, err := c.db.ExecContext(ctx, "DELETE FROM more_added_projects WHERE path = ?", path); err != nil && !isNoTable(err) {
			errs = append(errs, err)
		}
		out.Projects++
	}
	return out, errors.Join(errs...)
}
