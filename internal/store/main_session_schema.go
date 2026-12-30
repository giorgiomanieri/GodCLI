package store

// The session the user chose, in each project, to answer permission requests while they are away.
func init() {
	Register("main-session-001", `CREATE TABLE main_sessions (
		path TEXT PRIMARY KEY COLLATE NOCASE,
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL)`)
}
