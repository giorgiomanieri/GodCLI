package store

// The composer block: the permission mode each session starts its CLI with
// (the choice for new sessions of an agent under an empty session_id).
func init() {
	Register("composer-001-permission-modes", `CREATE TABLE composer_permission_modes (
	provider TEXT NOT NULL,
	session_id TEXT NOT NULL,
	mode TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (provider, session_id)
);`)
}
