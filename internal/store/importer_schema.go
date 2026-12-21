package store

// The CodeCLI/CloudCLI import was removed; its table stays (a shipped migration never goes away).

// The import block (data from CodeCLI and CloudCLI): what was already brought
// over, so a second import does not add it again.
func init() {
	Register("importer-001-ledger", `CREATE TABLE importer_ledger (
		category TEXT NOT NULL,
		item TEXT NOT NULL,
		imported_at INTEGER NOT NULL,
		PRIMARY KEY (category, item))`)
}
