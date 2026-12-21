# Import: contract between server and interface

The "Importa" section of the settings brings into GodCLI what Claude Code already has on this
computer. (The import from CodeCLI and CloudCLI was removed; its table `importer_ledger` stays in
the database, unused.)

## From Claude Code (instructions and memories)

`GET /api/import/claude` → `{ to, sources: [{ name, dir, default, categories: [{id, found, new, projects?}] }] }`:
the Claude folders of this computer other than the active account (`to`), usually `~/.claude`.
`POST /api/import/claude` `{ from, categories?, apply }` → `{ from, to, categories, applied }`
(404 `ACCOUNT_NOT_FOUND`, 400 `SAME_ACCOUNT`). Not through the tunnel. Code: `internal/agentcfg/importclaude.go`.

Categories: `instructions` (CLAUDE.md: copied when missing; added at the end when the target has
another text that neither contains it nor pulls it in with an `@` line), `memories`
(`projects/*/memory/*.md`: missing notes copied, a different note kept as `<name> (importato).md`,
`MEMORY.md` gets the lines it lacks), `agents`, `commands`, `skills` (files missing in the target
copied, existing ones kept). Nothing is overwritten; conversations are not copied (the catalog
already reads every account's folder).
