package store

// Tables of the sidebar block: the colour of each project folder. Nested sessions live in
// more_nested_sessions (more_schema.go), which the sessions MCP server fills too.
func init() {
	Register("sidebar-001-project-colors", `CREATE TABLE sidebar_project_colors (
		path TEXT PRIMARY KEY,
		color TEXT NOT NULL,
		updated_at INTEGER NOT NULL)`)
}
