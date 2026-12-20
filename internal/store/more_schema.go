package store

// Tables of the providers block (Cursor, OpenCode, plugins, the sessions MCP server).
func init() {
	Register("more-001-plugins", `CREATE TABLE more_plugins (
		name TEXT PRIMARY KEY,
		source TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 0,
		build_approved TEXT NOT NULL DEFAULT '',
		installed_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL)`)
	Register("more-002-nested-sessions", `CREATE TABLE more_nested_sessions (
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		parent_provider TEXT NOT NULL,
		parent_session_id TEXT NOT NULL,
		depth INTEGER NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (provider, session_id))`)
	Register("more-003-added-projects", `CREATE TABLE more_added_projects (
		path TEXT PRIMARY KEY,
		added_at INTEGER NOT NULL)`)
	Register("more-004-provider-sessions", `CREATE TABLE more_provider_sessions (
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		cwd TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (provider, session_id))`)
	Register("more-005-desktop-seen", `CREATE TABLE more_desktop_seen (
		key TEXT PRIMARY KEY,
		seen_at INTEGER NOT NULL)`)
}
