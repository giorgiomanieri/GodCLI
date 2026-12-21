package store

// The icons the user chose for rows of the sidebar (projects, sessions, worktrees), by row key.
func init() {
	Register("row-icons-001", `CREATE TABLE row_icons (
		key TEXT PRIMARY KEY,
		icon TEXT NOT NULL)`)
}
