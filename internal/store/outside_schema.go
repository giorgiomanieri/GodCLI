package store

// sidebar_auto_nested: the sessions GodCLI put by itself under the one that started them from its
// shell. Each is put there once, so one the person takes out stays out.
func init() {
	Register("sidebar-002-auto-nested", `CREATE TABLE sidebar_auto_nested (
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		at INTEGER NOT NULL,
		PRIMARY KEY (provider, session_id))`)
	// archived_at: its work is done, so the lists leave it out. Not the trash: nothing deletes it.
	Register("sidebar-003-auto-archived", `ALTER TABLE sidebar_auto_nested ADD COLUMN archived_at INTEGER`)
}
