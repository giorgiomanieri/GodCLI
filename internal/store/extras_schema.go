package store

// The extras block: queued, scheduled and draft messages, voice, API keys and webhooks.
func init() {
	Register("extras-001-messages", `CREATE TABLE extras_queue (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL,
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		cwd TEXT NOT NULL,
		text TEXT NOT NULL,
		images TEXT NOT NULL DEFAULT '[]',
		position INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX extras_queue_session ON extras_queue(provider, session_id, position);
	CREATE TABLE extras_scheduled (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL,
		provider TEXT NOT NULL,
		session_id TEXT NOT NULL,
		cwd TEXT NOT NULL,
		text TEXT NOT NULL,
		due_at INTEGER NOT NULL,
		status TEXT NOT NULL,
		late INTEGER NOT NULL DEFAULT 0,
		seen INTEGER NOT NULL DEFAULT 0,
		error TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		sent_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX extras_scheduled_due ON extras_scheduled(status, due_at);
	CREATE INDEX extras_scheduled_session ON extras_scheduled(provider, session_id);
	CREATE TABLE extras_drafts (
		user_id INTEGER NOT NULL,
		key TEXT NOT NULL,
		text TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (user_id, key)
	);`)
	Register("extras-002-voice", `CREATE TABLE extras_voice (
		user_id INTEGER PRIMARY KEY,
		base_url TEXT NOT NULL DEFAULT '',
		api_key TEXT NOT NULL DEFAULT '',
		stt_model TEXT NOT NULL DEFAULT '',
		tts_enabled INTEGER NOT NULL DEFAULT 0,
		tts_model TEXT NOT NULL DEFAULT '',
		tts_voice TEXT NOT NULL DEFAULT '',
		tts_format TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL
	);`)
	Register("extras-003-api-keys", `CREATE TABLE extras_api_keys (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		prefix TEXT NOT NULL,
		hash TEXT NOT NULL UNIQUE,
		projects TEXT NOT NULL DEFAULT '[]',
		active INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE extras_webhooks (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		url TEXT NOT NULL,
		secret TEXT NOT NULL,
		kinds TEXT NOT NULL,
		active INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL,
		last_at INTEGER NOT NULL DEFAULT 0,
		last_status INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT ''
	);`)
	// The voice's base URL was set from a phone: it is called only off this computer's network.
	Register("extras-004-voice-remote", `ALTER TABLE extras_voice ADD COLUMN set_remote INTEGER NOT NULL DEFAULT 0`)
}
