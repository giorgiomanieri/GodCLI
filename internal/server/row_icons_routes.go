package server

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

// Row icons: the icon the user chose for a project, a session or a worktree of the sidebar
// (right click, "Cambia icona"), kept on the server so every device shows it.
// A key is "project:<path>", "session:<provider>:<id>" or "worktree:<path>"; the icon is a short
// emoji from the picker's catalog (web/src/rowIcons.ts).
func registerRowIcons(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.DB == nil {
		return
	}
	db := d.DB
	mux.Handle("GET /api/sidebar/icons", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := map[string]string{}
		rows, err := db.QueryContext(r.Context(), "SELECT key, icon FROM row_icons")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "icons not readable")
			return
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				out[k] = v
			}
		}
		writeJSON(w, http.StatusOK, out)
	})))
	mux.Handle("PUT /api/sidebar/icons", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Key, Icon string }
		if !readJSON(w, r, &body, 8<<10) {
			return
		}
		if !validRowKey(body.Key) {
			writeCoded(w, http.StatusBadRequest, "BAD_KEY", "unknown row")
			return
		}
		icon := strings.TrimSpace(body.Icon)
		if utf8.RuneCountInString(icon) > 8 {
			writeCoded(w, http.StatusBadRequest, "BAD_ICON", "the icon is too long")
			return
		}
		var err error
		if icon == "" {
			_, err = db.ExecContext(r.Context(), "DELETE FROM row_icons WHERE key = ?", body.Key)
		} else {
			_, err = db.ExecContext(r.Context(), "INSERT INTO row_icons (key, icon) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET icon = excluded.icon", body.Key, icon)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "icon not saved")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"key": body.Key, "icon": icon})
	})))
}

func validRowKey(k string) bool {
	if len(k) > 1024 {
		return false
	}
	for _, p := range []string{"project:", "session:", "worktree:"} {
		if strings.HasPrefix(k, p) && len(k) > len(p) {
			return true
		}
	}
	return false
}
