# Import: contract between server and interface

Brings a user's things from CodeCLI (the program before GodCLI) and CloudCLI (claudecodeui,
which CodeCLI derives from) into GodCLI. Code: `internal/importer` (sources, reading, writing),
`internal/store/importer_schema.go` (table `importer_ledger`), `internal/server/importer_routes.go`,
`web/src/ImportSettings.tsx` (the "Importa" section of the settings window).

All routes need a signed-in user. Errors are `{"error": "...", "code": "..."}`. A JSON body must
be sent with `Content-Type: application/json` (else 415); unknown fields are refused (400).

**Through the tunnel (phones)**: nothing. `/api/import` is in the gate's `internalPaths`
(appended by `ImporterLocalOnly` in `importer_routes.go`) and the handlers also answer an empty
404 to a request marked as coming from the tunnel.

## Where the sources keep their data

| | Data folder | Database | Other |
|---|---|---|---|
| CodeCLI | `~/.codecli` | `auth.db` (or `DATABASE_PATH` of the install's `.env`) | voice in the install's `.env` (`VOICE_API_BASE_URL`, `VOICE_API_KEY`, `VOICE_STT_MODEL`, `VOICE_TTS_MODEL`, `VOICE_TTS_VOICE`) |
| CloudCLI | `~/.cloudcli` | `auth.db`; old versions `<install>/server/database/auth.db` | |
| both | `~/.claude-code-ui/plugins.json` | | plugins (listed only) |

The tables read: `sessions` (`provider`, `provider_session_id`, `custom_name`, `project_path`,
`moved_to_project_path`, `isArchived`), `session_pins`, `projects` (`project_path`,
`custom_project_name`, `isStarred`, `isArchived`), `scheduled_messages` (`status = 'pending'`),
`notification_channel_endpoints` (`channel = 'webhook'`: `label`, `metadata_json.url`),
`user_preferences` (`appearance`, `theme`, `userLanguage`, of the first user), and only counted
`api_keys` and `provider_models`. Missing tables or columns (older versions) are skipped.
CodeCLI has `paired_phones` or `session_handoffs`, CloudCLI neither: that is how `kind` is told.

**Read only.** A source's files are opened only for reading: the database (and its `-wal` and
`-journal`, when there) is copied into `<DataDir>/import-<random>/`, the copy is opened, and the
folder is deleted at the end (and at the next start, if a crash left it). SQLite never opens the
original, so it cannot write a `-shm` or a checkpoint there. Copy at most 1 GB.

**Paths.** Absolute local paths only: no network shares (`\\server\…`, also when a link leads
there), no NUL; links and junctions are followed (`safepath.Real`); nothing inside GodCLI's own
data folder. A folder is read as: `.env` (its `DATABASE_PATH`, relative to the folder), else
`auth.db`, else `server/database/auth.db`. A file must start with the SQLite header and hold
`users` and one of `sessions`, `projects`, `user_preferences`.

## Routes

`Source`: `{ "path", "kind": "codecli" | "cloudcli", "database", "envFile"?, "size", "modifiedAt", "standard" }`

`Report`: `{ "source": Source, "categories": [ { "id", "found", "new" } ], "listOnly": [ { "id", "count", "names"?, "reason" } ],
"language"?: "it" | "en" | "fr" | "es" | "de", "voice"?: { "host", "hasKey", "sttModel"?, "ttsModel"?, "ttsVoice"? }, "applied" }`

- `GET /api/import/sources` → `{ "sources": Source[], "categories": [...] }`: the installations found in
  `~/.codecli`, `~/.cloudcli`, `%APPDATA%/npm/node_modules/@siteboon/claude-code-ui` and
  `…/@cloudcli-ai/cloudcli`, one per database.
- `POST /api/import/preview` body `{ "path" }` → `Report` with `applied: false`: every category, `found`
  in the source and `new` for GodCLI. Runs the import in a transaction that is rolled back, so the
  numbers are exactly what an import would do; nothing is written.
- `POST /api/import` body `{ "path", "categories": ["titles", …] }` → `Report` with `applied: true` and,
  for the chosen categories, `new` = what was written. One transaction: all or nothing.

| Code | Status | When |
|---|---|---|
| `PATH_INVALID` | 400 | empty, relative, network share, NUL, over 1024 characters |
| `SOURCE_IS_GODCLI` | 400 | inside GodCLI's data folder |
| `SOURCE_NOT_FOUND` | 404 | nothing there, or no database in the folder |
| `SOURCE_INVALID` | 400 | not SQLite, or not a CodeCLI/CloudCLI database |
| `SOURCE_TOO_LARGE` | 413 | over 1 GB |
| `SOURCE_UNREADABLE` | 422 | the copy cannot be read (the program was writing: close it and retry) |
| `IMPORT_BUSY` | 409 | another preview or import is running |
| `CATEGORY_INVALID` | 400 | empty list or unknown category |

## Categories

Idempotent: running the import again adds nothing twice. GodCLI's own choices win: a title, pin or
archive already set in GodCLI is kept; scheduled messages and webhooks are remembered in
`importer_ledger` (`category`, `item` = the source's message id, the webhook URL), so one deleted
in GodCLI does not come back.

| id | From | Into GodCLI |
|---|---|---|
| `titles` | `sessions.custom_name`, `projects.custom_project_name` | `session_prefs.title`, `project_prefs.name` where empty (one line, 200 characters) |
| `pins` | `session_pins` (latest pin on top), `projects.isStarred` | `pinned_at` where not set |
| `archived` | `sessions.isArchived`, `projects.isArchived` | `archived_at` where not set |
| `projects` | projects with no session in the source, whose folder exists | `more_added_projects` (skipped when GodCLI already has sessions there) |
| `appearance` | `appearance` (palette avorio/grafite/salvia/notte → ivory/graphite/sage/night, accent, UI and terminal font, UI size 13–18), CloudCLI `theme` | `user_settings.appearance` (`new` = fields that change) |
| `language` | `userLanguage` | not stored: the answer's `language`, which the interface applies (it keeps the language in the browser) |
| `scheduled` | pending, due between now and a year, Claude or Codex session with its provider id and folder | `extras_scheduled` (`pending`), within the 200 pending; the composer's options (model, attachments) are not carried |
| `webhooks` | `notification_channel_endpoints` of channel `webhook`, URL passing `extras.CheckURL` | `extras_webhooks` **turned off**, all kinds, a **new secret** (GodCLI signs differently: `X-GodCLI-Signature`); at most 10 |
| `voice` | the install's `.env` | `extras_voice` only when GodCLI has no voice server yet; the key is written to GodCLI's database and never sent back (`hasKey` only) |

Session keys: `provider` (`claude`, `codex`, `cursor`, `opencode`; others skipped) and
`provider_session_id`, else `session_id` (old CloudCLI). Ids with `/`, `\` or over 200 characters are skipped.

**Listed only** (`listOnly`): `apiKeys` (`reason: notPortable`: GodCLI accepts only its own `gdk_`
keys and keeps their SHA-256; a CodeCLI key would never authenticate, so none is read, only counted),
`plugins` (`reinstall`: names from `plugins.json`), `models` (`noLibrary`: GodCLI has no custom
model list). MCP servers live in Claude's and Codex's own configuration, which GodCLI already uses.

**Never imported**: users and passwords (GodCLI's user exists already), paired phones and their keys,
push subscriptions, VAPID and JWT signing keys, the tunnel's secrets, `app_config` tokens, GitHub
tokens and other `user_credentials`, drafts.

## Interface

`ImportSettings` (settings tab `import`, label `importer.tab`): the installations found (the first
one previewed at once), "Altra cartella o file" with Analizza, the categories with checkboxes (those
with something new are ticked), the listed-only notes, "Importa selezionati". After an import it
sets the language, reloads the settings and the sidebar's projects. From a phone: only a line saying
it is done from the computer.
