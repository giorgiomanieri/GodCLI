package store

// The questions the user answered in the chat (AskUserQuestion through the permission card),
// kept so the chat still shows them once answered: a session in Code Mode asks them from inside
// a script, so its transcript holds no trace of them.
func init() {
	Register("questions-001-answered", `CREATE TABLE chat_answered_questions (
		id TEXT PRIMARY KEY,
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		questions TEXT NOT NULL,
		answers TEXT NOT NULL,
		asked_at INTEGER NOT NULL,
		answered_at INTEGER NOT NULL);
	CREATE INDEX chat_answered_questions_session ON chat_answered_questions (provider, session_id, asked_at)`)
}
