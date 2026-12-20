package store

// The agents block: the account each agent starts new sessions with, and
// Claude's Code Mode (the general choice under an empty session_id, and the mode
// each session was first started in).
func init() {
	Register("agentcfg-001-choices", `CREATE TABLE agentcfg_active (
	provider TEXT PRIMARY KEY,
	name TEXT NOT NULL
);
CREATE TABLE agentcfg_codemode (
	session_id TEXT PRIMARY KEY,
	enabled INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);`)
	// A table of an earlier version, which agentcfg-003 drops.
	Register("agentcfg-002-local", `CREATE TABLE agentcfg_local (
	session_id TEXT PRIMARY KEY,
	created_at INTEGER NOT NULL
);`)
	Register("agentcfg-003-drop-local", `DROP TABLE IF EXISTS agentcfg_local;`)
}
