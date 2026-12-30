# Providers and plugins: contract between server and interface

Cursor and OpenCode as agents next to Claude and Codex, the sessions MCP server
inside the exe, and GodCLI plugins. All routes need a signed-in user unless said
otherwise. Errors are `{"error": "...", "code": "..."}` (`code` where a route has one).

## Agents

`GET /api/agents` lists four agents, in this order: `claude`, `codex`, `cursor`, `opencode`.
`Agent` gains two fields:
```json
{ "provider": "cursor", "installed": false, "version": "", "latest": "", "updateAvailable": false,
  "models": [{ "id": "auto", "label": "Auto", "efforts": [], "defaultEffort": "" }], "defaultModel": "auto",
  "installUrl": "https://cursor.com/cli", "perTurn": true }
```
- `installUrl`: the official install page. The interface shows a CLI that is not
  installed as such, with this link, instead of starting a session.
- `perTurn`: the CLI runs one process per message (Cursor, OpenCode). It has no
  terminal, no `/clear`, and GodCLI does not update it (`updateAvailable` is always false).
- Installed: `cursor-agent --version` / `opencode --version` answers.
- Models: Cursor has a fixed list (`auto` first); the CLI cannot list them.
  OpenCode runs `opencode models`. The answer is cached for 5 minutes, or 30 seconds
  when empty, and falls back to a short list. Its ids are `provider/model`.

## Sessions and messages

Cursor and OpenCode sessions are listed like the others (`provider` `cursor` or
`opencode`) in `GET /api/projects`, `GET /api/projects/sessions`, `GET /api/archived`,
search, and `GET /api/sessions/{provider}/{id}/messages`. The same normalized messages
are returned (text, thinking, tool_use with its `toolResult`, task_notification for an
OpenCode error). Rename, pin and archive work as usual.

`DELETE /api/sessions/cursor|opencode/{id}` → 404 `SESSION_NOT_FOUND`: their history is
a database GodCLI does not write to.

Where they come from: GodCLI keeps a mirror of each session,
`<data>/mirrors/<provider>/<id>.jsonl` (first line `{"type":"godcli_mirror", ...}`, then one
normalized message per line). The mirrors are rewritten from the CLI's own history every
20 s when it changed, and every 1.5 s during a turn. GodCLI only reads that history
(read-only SQLite):
- Cursor: `~/.cursor/chats/<md5 of the folder>/<chat id>/store.db`. The project folder is
  the one GodCLI started the chat in, or a known folder whose md5 matches, or the
  `workspacePath=` of `~/.cursor/projects/**/worker.log`. A chat whose folder is unknown
  is not listed. Message times are not stored by Cursor: they are spread from the chat's
  start.
- OpenCode: `$XDG_DATA_HOME/opencode/opencode.db`, else `~/.local/share/opencode/opencode.db`.
  Main sessions only (no subagents, archived ones or side-question forks).

## Chat

The chat routes are the same as for Claude and Codex.

- `POST /api/chat/send` with `provider: "cursor" | "opencode"`. Without `sessionId` it
  starts a session and answers once the CLI has given its id (at most 90 s); a CLI that
  fails before that answers 400 with its error (for example "Cursor Agent non è
  installato: https://cursor.com/cli"). `terminalId` is always "". A message sent during
  a turn waits for its end.
  - `model`: a model id. For OpenCode `provider/model` and `effort` (its "variant") apply
    on every message, not only at the start.
  - `codeMode` (bool, optional, every provider) is the Code Mode of a new Claude session
    (see docs/AGENTS.md).
- Events on `/api/events`:
  - `session_started`.
  - `activity`: `state` is `working` (with `tool`), `waiting` or `idle`. An `idle` that
    ends a failed turn carries `error` (one line, at most 500 characters), and the
    interface should show it.
  - `messages`, as for the others (from the mirror).
- `POST /api/chat/interrupt` stops the turn and drops the messages waiting for it.
  - Cursor: its process tree is ended.
  - OpenCode: the session is aborted, then its server is ended.
- Permissions:
  - OpenCode's prompts become the usual `permission` cards: `toolName` is OpenCode's
    permission (`bash`, `edit`, ...) and `input` is `{ "permission", "patterns", "metadata" }`.
    Allow means `once`, "always allow" means `always`, deny or no answer means `reject`.
  - OpenCode's questions are declined: they have no card yet.
  - Cursor in print mode asks nothing: it runs with its own permission settings, and
    GodCLI does not pass `--force`. When Cursor asks to trust the folder, the turn is run
    again with `--trust`.
- `POST /api/chat/switch`: any of the four agents to any other, in `handoff` or
  `transcript` mode. In `transcript` mode a Cursor or OpenCode session's transcript is
  its mirror. `clear` stays Claude only.
- How the CLIs run:
  - `cursor-agent [--resume=<id>] -p <text> [--model m] --output-format stream-json [--trust]`
    in the session's folder. When it is a `.cmd` shim, every argument is escaped for
    cmd.exe and the text is put on one line, since cmd.exe cuts an argument at its first
    newline.
  - `opencode serve --hostname=127.0.0.1 --port=<free port>` with a random password
    (`OPENCODE_SERVER_PASSWORD`), started for the turn and ended after it. It is then
    driven over HTTP: `/event`, `/session`, `/session/{id}/prompt_async`,
    `/permission/{id}/reply`, `/session/{id}/abort`.
  - Both have a hidden window and a 4 h limit per turn.

## Projects added by hand

`catalog.AddProject(path)` (used by the MCP tool `add_project`) makes an existing absolute
local folder a project with no sessions. It is listed in `GET /api/projects` with
`sessionCount: 0` and can be renamed, pinned and archived like the others.

## Sessions MCP server

`godcli mcp-sessions` is a stdio MCP server (one JSON-RPC 2.0 message per line; protocol
2025-06-18, 2025-03-26 or 2024-11-05, the client's when it is one of these).

How each CLI gets it:
- Claude: `--mcp-config <data>/mcp-sessions.json` (server `godcli-sessions`).
- Codex: `-c mcp_servers.godcli_sessions.*` (`env_vars`: GODCLI_HOOK_URL, GODCLI_HOOK_TOKEN,
  GODCLI_TERMINAL_ID; `tool_timeout_sec=90`;
  `list_sessions`, `open_session` and `create_nested_session` with `approval_mode=approve`, or a session
  running with `approval_policy=never` could not reach another one).
- Cursor and OpenCode do not get it.

Each `tools/call` becomes `POST {GODCLI_HOOK_URL}/api/hooks/mcp/{tool}`, with the header
`X-GodCLI-Hook-Token` and the body `{ "terminalId": "...", "arguments": {...} }` (60 s timeout).
A 2xx answer is the tool's JSON text; any other answer is a result with `isError` and the
error text. Nothing is ever deleted.

The route answers only loopback requests that carry the hook token (403 `FORBIDDEN`), and
never through the tunnel. The body is at most 1 MB; unknown fields give 400; an unknown
tool gives 404 `UNKNOWN_TOOL`.

A `Session` is `{ "provider", "sessionId", "title", "project", "lastActivity", "pinned",
"archived", "state", "open" }`. `state` is working | waiting | starting | idle | closed, and
`open` means the state is not closed.

Tools:
- `list_projects {}` → `{ "projects": Project[] }` (not archived).
- `list_sessions { project?, includeArchived?, limit? }` → `{ "sessions": Session[], "total": n }`,
  newest first. `limit` defaults to 100 and is capped at 200.
- `open_session { provider, sessionId?, project?, title?, message, afterTurn? }` → `{ provider, sessionId, new, wasOpen }`; a Claude or Codex session that is working reads it in its running turn → `midTurn: true`; a Claude session that asks the person a question goes on without the answer and reads it now → `midTurn: true` (the card stays, and the answer reaches it later as a message); one waiting for a permission → `{ provider, sessionId, queued: true }`, read as soon as they answer; with `afterTurn` → `queued: true`, delivered when the turn ends, or into it after 2 minutes; for another agent that is working → `queued: true`, delivered when the turn ends.
  - It resumes the session in its own folder. Without `sessionId` it starts a session in
    `project`, which must be a known or added project; `title` names it in the sidebar.
  - The text is prefixed "[Message from another GodCLI session (p id), not typed by the user]".
  - Errors: 409 `SESSION_IS_CALLER`, `SESSION_BUSY` (working/waiting/starting),
    `SESSION_ARCHIVED`, `FOLDER_MISSING`; 404 `SESSION_NOT_FOUND`, `PROJECT_NOT_FOUND`;
    400 `PROJECT_REQUIRED`, `MESSAGE_REQUIRED`, `INVALID_PROVIDER`, `INVALID_PATH`,
    `UNKNOWN_PROVIDER`; 502 `SEND_FAILED`.
- `create_nested_session { provider, message, project? }` →
  `{ provider, sessionId, project, depth, parent: {provider, sessionId} }`.
  - The caller must be a GodCLI terminal (403 `NOT_A_GODCLI_SESSION`).
  - The folder defaults to the caller's.
  - `depth` is the parent's depth + 1, where a top-level session has depth 0. It is at most
    2 (409 `NESTING_TOO_DEEP`), with at most 20 children per parent (409 `TOO_MANY_NESTED`).
  - The child is recorded in `more_nested_sessions`.
- Only for Codex, which hands audio to its model (gpt-6.3-astra takes it; for the others Codex says the audio was
  left out). They run in the MCP process itself (`godcli mcp-sessions audio`), not in the server, and return an
  MCP `audio` block (MP3, 4 MB at most) and a line of text:
  - `listen_audio_file { path, start?, seconds? }`: a local audio or video file, at most 5 minutes a call. It
    uses ffmpeg; without it, only an MP3 or WAV of up to 4 MB. No network paths and no playlists. A sound under
    1 s gets silence after it. The result is checked for real audio frames: an MP3 with only its header is
    refused by the API at every later turn of the session, since it stays in the conversation.
  - `listen_pc_audio { seconds? }`: records the default output (WASAPI loopback, Windows only; 15 s, 60 at most),
    every program together and never the microphone. Nothing is written to disk by GodCLI; Codex keeps the audio
    in its own transcript.
- `rename_project { path, name }`, `archive_project { path, archived? = true }` and
  `add_project { path }` → `{ "project": Project }`; 404 `PROJECT_NOT_FOUND`.
- `archive_sessions { sessions: [{provider, sessionId}] (1–50), archived? = true }` →
  `{ "results": [{ provider, sessionId, ok, archived, error? }] }`. When archiving, the
  caller and busy sessions are left as they are.

Paths must be absolute and local: UNC paths, device paths, `..` and NUL are refused.

## Plugins

All routes need a signed-in user, except the UI files, which carry a token in their path.
Through the tunnel only `GET /api/plugins`, `GET …/frame`, `GET …/ui/…` and `…/rpc/…` exist;
the rest answer 404.

`Plugin`:
```json
{ "name": "...", "displayName": "...", "version": "...", "description": "...",
  "source": "https://... (git URL without credentials)", "enabled": false, "hasServer": true,
  "build": { "command": ["npm", "run", "build"], "approved": false },
  "status": "disabled", "error": "...", "installedAt": "...", "updatedAt": "..." }
```
- `build` is null when the manifest declares none; `error` is optional.
- `status` is one of disabled, build_needed, ready, running, starting, failed, stopped, broken.

Routes:
- `GET /api/plugins` → `{"plugins": Plugin[]}`, by name.
- `POST /api/plugins {"url":"https://…"}` → 201 `Plugin`. The plugin is installed disabled.
  - 400 `BAD_URL`, 409 `PLUGIN_EXISTS`,
    422 `MANIFEST_MISSING`|`MANIFEST_INVALID`|`GIT_FAILED`, 504 `GIT_TIMEOUT`.
- `GET /api/plugins/{name}` → `Plugin`; 404 `PLUGIN_NOT_FOUND`.
- `PATCH /api/plugins/{name} {"enabled":bool}` → `Plugin`. Its server starts or stops.
- `POST /api/plugins/{name}/update` → `Plugin`. Runs `git pull --ff-only`; an invalid
  manifest rolls the update back, and the build approval is reset.
- `DELETE /api/plugins/{name}` → 204. The folder and its plugins-data go to the Recycle
  Bin (elsewhere `<DataDir>/trash`).
- `GET /api/plugins/{name}/build` → `{"declared","command","approved"}`.
- `POST /api/plugins/{name}/build {"confirm":true,"command":[exact argv]}` → `{"ok","exitCode","output","plugin"}`.
  - `output` is the last 8 KB; the timeout is 10 minutes.
  - The build counts as approved (sha256 of argv + HEAD) only if it exits 0.
  - 400 `CONFIRM_REQUIRED`, 409 `NO_BUILD`|`BUILD_CHANGED`.
- `GET /api/plugins/{name}/frame` → `{"url":"/api/plugins/{name}/ui/<token>/<entry>"}`.
  - The token is an HMAC (key kept in memory), valid 12 h.
  - 409 `PLUGIN_DISABLED`|`BUILD_NEEDED`.
- `GET /api/plugins/{name}/ui/{token}/{path...}` → a file of the ui folder.
  - Headers: a restrictive CSP (`default-src 'none'; script-src 'self'; ... frame-ancestors 'self'`),
    `X-Frame-Options: SAMEORIGIN`, `Access-Control-Allow-Origin: *` (modules in an
    opaque-origin frame).
  - 404 for a wrong or expired token, a disabled plugin, `..`, or links out.
- `ANY /api/plugins/{name}/rpc/{path...}` → proxied to `http://127.0.0.1:port/{path}?query`.
  - Stripped from the request: Cookie, Authorization, Proxy-Authorization, X-GodCLI-*,
    X-Forwarded-*, Forwarded, Referer and hop headers.
  - Removed from the reply: Set-Cookie and ACAO; a CSP `sandbox` is added.
  - 413 `BODY_TOO_LARGE` (over 10 MB), 502 `PLUGIN_NOT_RUNNING`|`PLUGIN_UNREACHABLE`,
    400 `BAD_PATH`.

`manifest.json`:
- `name` matches `^[a-z0-9][a-z0-9-]{0,39}$`; also `version`, `displayName` (≤60) and
  `description` (≤500).
- `ui`: `{ "dir": "ui", "entry": "index.html" }` are the defaults.
- `server` and `build`: `{ "command": [argv] }`. `argv[0]` is a bare program name on PATH,
  or a plain path inside the plugin folder; at most 32 arguments of at most 1 KB each.
- The file is at most 64 KB; unknown fields are refused.

The server:
- Prints `{"ready":true,"port":N}` within 30 s.
- Runs with a minimal environment: PATH, PATHEXT, SystemRoot, SystemDrive, windir, ComSpec,
  TEMP, TMP, HOME and USERPROFILE (its own data folder), and GODCLI_PLUGIN_NAME.
- Is restarted up to 3 times (after 1 s, 2 s, 4 s), then marked "failed".
- Is ended as a whole process tree.
- Enabled plugins start with GodCLI.

The tab shows the UI in `<iframe sandbox="allow-scripts">`. It reaches its server only by
postMessage: `{type:"godcli-rpc", id, method (GET|POST|PUT|PATCH|DELETE), path, body}` →
`{type:"godcli-rpc-result", id, status, body}`, which the tab forwards to `…/rpc/…`.

## Terminals

The environment of a terminal is GodCLI's own with the launch's variables applied; a
variable set twice keeps its last value, and on Windows names are compared ignoring case.
So an account profile's `CLAUDE_CONFIG_DIR` / `CODEX_HOME` replaces the one GodCLI was
started with.

## Codex sessions whose every turn fails

A Codex turn that fails only writes `task_complete` with an `error` in the rollout. When the API refused the
conversation itself (`bad_request`, or an `invalid_request_error` passed on), `internal/chat/codexfail.go`:

- looks in the rollout for sounds and pictures no model can read (`internal/media`). If there are any it ends the
  CLI, keeps the file as it was in `<rollout>.jsonl.before-repair`, replaces only those items with a line of text
  (the compacted history too), resumes the session and tells it. At most 3 times a session while GodCLI runs;
- otherwise, at the second turn in a row refused for the same reason, shows the session as stuck: a notification,
  a banner in the chat, `stuck` in `list_sessions`, and a message to the session it is nested under, if open.
  The next turn that works ends it.
