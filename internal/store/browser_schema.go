package store

// Tables of the browser block (the browser MCP server and its panel).
func init() {
	Register("browser-001-settings", `CREATE TABLE browser_settings (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		enabled INTEGER NOT NULL DEFAULT 0,
		visible INTEGER NOT NULL DEFAULT 0,
		idle_minutes INTEGER NOT NULL DEFAULT 30,
		updated_at INTEGER NOT NULL)`)
}
