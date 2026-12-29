package store

// Cloud runs: what the user approved for a project, and the commands sent to its cloud session.
func init() {
	Register("cloudrun-001", `CREATE TABLE cloud_projects (
		path TEXT PRIMARY KEY COLLATE NOCASE,
		repo TEXT NOT NULL,
		files TEXT NOT NULL,
		setup TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		account TEXT NOT NULL DEFAULT '',
		uses INTEGER NOT NULL DEFAULT 0);
	CREATE TABLE cloud_runs (
		id TEXT PRIMARY KEY,
		project TEXT NOT NULL COLLATE NOCASE,
		dir TEXT NOT NULL,
		command TEXT NOT NULL,
		changed TEXT NOT NULL DEFAULT '[]',
		minutes INTEGER NOT NULL,
		commit_sha TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		session TEXT NOT NULL DEFAULT '',
		state TEXT NOT NULL,
		created INTEGER NOT NULL,
		started INTEGER NOT NULL DEFAULT 0,
		ended INTEGER NOT NULL DEFAULT 0,
		exit_code INTEGER NOT NULL DEFAULT 0,
		seconds INTEGER NOT NULL DEFAULT 0,
		output TEXT NOT NULL DEFAULT '',
		error TEXT NOT NULL DEFAULT '');
	CREATE INDEX cloud_runs_project ON cloud_runs (project, created)`)
}
