package store

// Tables of project sharing (internal/projshare): which projects keep their sessions in the
// project folder, and what was last synced for each session.
func init() {
	Register("share-001-projects-sessions", `CREATE TABLE share_projects (
		path TEXT PRIMARY KEY,
		mode TEXT NOT NULL,
		updated_at INTEGER NOT NULL);
	CREATE TABLE share_sessions (
		project TEXT NOT NULL,
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		shared_sha TEXT NOT NULL,
		local_size INTEGER NOT NULL,
		local_mtime INTEGER NOT NULL,
		meta_sha TEXT NOT NULL,
		synced_at INTEGER NOT NULL,
		PRIMARY KEY (project, provider, session_id))`)
	Register("share-002-config", `CREATE TABLE share_config (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL)`)
	Register("share-003-files", `CREATE TABLE share_files (
		scope TEXT NOT NULL,
		name TEXT NOT NULL,
		sha TEXT NOT NULL,
		PRIMARY KEY (scope, name))`)
	// assets: what happens to a chat attachment of the project, "ask" or "always" (copied to its folder).
	Register("share-004-assets", `ALTER TABLE share_projects ADD COLUMN assets TEXT NOT NULL DEFAULT 'ask'`)
}
