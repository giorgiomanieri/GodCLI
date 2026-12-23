# Agents: contract between server and interface

Accounts, permissions, MCP servers, skills, Code Mode, mods and GodCLI's hooks for
Claude Code and Codex. Everything is read from and written to the CLIs' own files;
GodCLI keeps only which account is active and the Code Mode choices (SQLite).

All routes need a signed-in user. Every route under `/api/agents` reads or writes the
CLIs' configuration and is **refused through the tunnel** (phones): the gate already
lists `/api/agents` as internal. `/api/codemode` is GodCLI's own choice and works
through the tunnel too. Errors are `{"error": "...", "code": "..."}`; `{provider}` is
`claude` or `codex` (404 `NOT_FOUND` otherwise).

**Writes** are atomic (temporary file in the same folder, then rename), keep every key
and comment GodCLI does not touch (JSON keys keep their order; TOML is edited line by
line), and the first time GodCLI changes a file it keeps a copy next to it as `<file>.bak`.
A file that is not valid JSON/TOML is never rewritten: 409 `CONFIG_INVALID`. A file that is
a link: 409 `CONFIG_IS_LINK`.

**Projects**: routes that take `project` accept only an absolute local folder (no UNC, no
`.`/`..`) that exists (404 `PROJECT_NOT_FOUND`) and where GodCLI knows sessions
(403 `PROJECT_UNKNOWN`); a link that leads outside the project gives 403 `PATH_OUTSIDE`.

## Accounts

Each agent has its own folder (`default`: `~/.claude` or `CLAUDE_CONFIG_DIR`; `~/.codex` or
`CODEX_HOME`) and any number of profiles GodCLI creates in `~/.godcli/accounts/<provider>/<name>`,
used as `CLAUDE_CONFIG_DIR` / `CODEX_HOME`. New sessions start with the **active** account;
a resumed session starts with the account whose folder holds its transcript. The catalog
lists the sessions of every profile.

`Account`:
```json
{ "provider": "claude", "name": "work", "default": false, "dir": "C:\\Users\\me\\.godcli\\accounts\\claude\\work",
  "active": true, "signedIn": true, "method": "subscription", "email": "me@example.com",
  "plan": "max", "organization": "Me" }
```
`method`, `email`, `plan`, `organization` only when the CLI's files say so (Claude:
`.credentials.json` subscriptionType, `.claude.json` oauthAccount; Codex: the claims of
`auth.json`'s id token). Tokens and keys are never returned.

- `GET /api/agents/{provider}/accounts` → `{ "accounts": Account[], "active": "default" }` (default first, then by name).
- `POST /api/agents/{provider}/accounts` body `{ "name": "work", "login"?: true }` → `{ "account": Account, "terminalId"?: "..." }`.
  Names: 1–32 of `a-z 0-9 - _`, not `default` or `active` (400 `ACCOUNT_NAME_INVALID`); 409 `ACCOUNT_EXISTS`.
  With `login` (default true) the CLI starts in a terminal with the profile: it asks how to sign
  in there and the user answers in that terminal (400 `LOGIN_NOT_STARTED` if it cannot start).
- `POST /api/agents/{provider}/accounts/{name}/login` → `{ "terminalId": "..." }`: the same for an existing account.
- `PUT /api/agents/{provider}/accounts/active` body `{ "name": "work" }` → like GET. 404 for an unknown account.
- `DELETE /api/agents/{provider}/accounts/{name}` → 204. Moves the profile folder (with its sessions)
  to the Windows Recycle Bin; elsewhere it is deleted. Only profiles GodCLI created: 400 `ACCOUNT_DEFAULT`
  for `default`, 409 `ACCOUNT_IN_USE` while a session of it runs in GodCLI. An active profile removed: `default` becomes active.
- `GET /api/agents/{provider}/sessions/{id}/account` → `{ "account": "work" }`: the account a session resumes with
  (the one whose folder holds its transcript). 404 for an unknown session.
- `PUT /api/agents/{provider}/sessions/{id}/account` body `{ "name": "work" }` → `{ "account": "work", "moved": true }`:
  moves a session to another account. Its CLI is stopped, then its files go to the same place in that
  account's folder (Claude: `projects/<folder>/<id>.jsonl` and `<id>/`, `file-history/<id>/`, `todos/<id>-*.json`;
  Codex: the rollout under `sessions/`), and the next message resumes it with that account's login.
  409 `SESSION_BUSY` during a turn or a question, 409 `SESSION_EXISTS` when the other account already has it,
  404 for an unknown session or account. `moved: false` when it is already there.

## Permissions

`ClaudeRules` (one settings file):
```json
{ "scope": "user", "path": "C:\\Users\\me\\.claude\\settings.json", "exists": true,
  "allow": ["Read"], "ask": [], "deny": ["Bash(rm:*)"], "defaultMode": "" }
```
Scopes: `user` (`<account>/settings.json`), `project` (`<project>/.claude/settings.json`),
`local` (`<project>/.claude/settings.local.json`).

- `GET /api/agents/claude/permissions?project=...` → `{ "account": "default", "claude": ClaudeRules[] }`
  (`user`, then `project` and `local` when a project is given).
- `PUT /api/agents/claude/permissions` body `{ "scope", "project"?, "allow": [], "ask": [], "deny": [], "defaultMode"?: "" }`
  → the new `ClaudeRules`. Lists replace the old ones (trimmed, duplicates and empty lines dropped; at most 500,
  each at most 1000 characters without new lines: 400 `RULE_INVALID`); an empty list removes its key.
  `defaultMode`: `""` (removes it), `default`, `acceptEdits`, `plan`, `dontAsk` (400 `MODE_INVALID`; `bypassPermissions` is left to the CLI).
- `GET /api/agents/codex/permissions` → `{ "account": "default", "codex": { "path", "exists", "approvalPolicy": "on-request", "sandboxMode": "workspace-write" } }`.
- `PUT /api/agents/codex/permissions` body `{ "approvalPolicy": "", "sandboxMode": "" }` → the new policy.
  `approvalPolicy`: `untrusted | on-failure | on-request | never`; `sandboxMode`: `read-only | workspace-write | danger-full-access`;
  `""` removes the key (the CLI's default). 400 `POLICY_INVALID` / `SANDBOX_INVALID`.

## MCP servers

`McpServer` (secrets masked: every env and header value, args like `--token=x` or the word after
`--api-key`, passwords and secret-named query values of an address become `••••••`):
```json
{ "name": "db", "scope": "user", "transport": "stdio", "command": "npx", "args": ["db-mcp", "--token=••••••"],
  "env": [{ "key": "DB_PASSWORD", "value": "••••••" }], "enabled": true, "canToggle": false }
```
HTTP servers have `url`, `headers` and, for Codex, `bearerTokenEnv` (the variable's name).

- `GET /api/agents/{provider}/mcp?project=...` → `{ "account", "servers": McpServer[], "files": { "user": "...", "project"?: "..." } }`.
  Claude: `mcpServers` of the account's `.claude.json` (scope `user`) and of `<project>/.mcp.json` (scope `project`).
  Codex: `[mcp_servers.<name>]` of `config.toml` (scope `user`).
- `POST /api/agents/{provider}/mcp` body
  `{ "scope": "user", "project"?, "name", "transport": "stdio|http|sse", "command", "args": [], "env": {}, "url", "headers": {} }`
  → the list. Names `[A-Za-z0-9][A-Za-z0-9_-]{0,63}` (400 `MCP_NAME_INVALID`); stdio needs a command
  (`MCP_COMMAND_INVALID`), http/sse an http(s) address (`MCP_URL_INVALID`); variable names
  `[A-Za-z_][A-Za-z0-9_]*` (`MCP_ENV_INVALID`), header names a token and values without new lines (`MCP_HEADER_INVALID`);
  Codex has no sse (`MCP_TRANSPORT_INVALID`); 409 `MCP_EXISTS`.
- `DELETE /api/agents/{provider}/mcp/{scope}/{name}?project=...` → 204; 404 when not there.
- `PATCH /api/agents/{provider}/mcp/{name}` body `{ "enabled": false }` → the list. Codex only (`enabled = false`
  in the server's table; turning it on removes the key); Claude's files have no switch: 400 `MCP_NO_TOGGLE`.

## Skills

**Panel beside the chat** (`web/src/SkillsPanel.tsx`, the "Skill" button next to Chat and Terminale): the skills of
Claude or Codex, to read, edit and delete, and "Crea skill", a chat with Claude where the skill is asked about,
planned and written. That chat is followed beside the tab's one (`watch` with `side` on `/api/events`).

`Skill`:
```json
{ "name": "pdf", "description": "Reads PDF files.", "scope": "user", "plugin": "", "path": "C:\\...\\skills\\pdf", "deletable": true }
```
A skill is a folder with `SKILL.md`; `description` comes from its front matter. Claude: `project`
(`<project>/.claude/skills`), `user` (`<account>/skills`), `plugin` (`skills/` of each plugin in
`plugins/installed_plugins.json`, with `plugin` set). Codex: `project` (`<project>/.agents/skills`),
`user` (`<account>/skills`, `~/.agents/skills`), `system` (`<account>/skills/.system`). Plugin and system skills are read only.

- `GET /api/agents/{provider}/skills?project=...` → `{ "skills": Skill[], "trash": "recycle" }` (`trash`: `recycle` on
  Windows, `delete` elsewhere: the interface says where a deleted skill goes).
- `GET /api/agents/{provider}/skills/{scope}/{name}?project=...&plugin=...` → `{ "skill": Skill, "content": "..." }` (SKILL.md, at most 256 KB).
- `DELETE /api/agents/{provider}/skills/{scope}/{name}?project=...` → 204: to the Recycle Bin (deleted off Windows).
  The interface asks first. 404 for read-only or unknown skills.
- `PUT /api/agents/{provider}/skills/{scope}/{name}` `{ "content": "...", "project": "..." }` → 204: rewrites the
  SKILL.md of a `user` or `project` skill (at most 256 KB; 400 `SKILL_NO_DESCRIPTION` without a description in its
  front matter, 403 `SKILL_READ_ONLY` for the others).
- `POST /api/agents/claude/skills/creator` `{ "project": "..." }` → `{ "cwd": "..." }`: the folder the chat that creates
  skills runs in (`~/.godcli/skill-creator/…`, one for each project), with a `CLAUDE.md` that gives the process of
  Anthropic's skill-creator and the folders skills go in. Sessions there are no project and get no work queue.
- `POST /api/agents/{provider}/skills/install`, two forms → the installed `Skill`:
  - JSON `{ "scope": "user|project", "project"?, "folder": "C:\\..." }`: copies a folder on this computer that is inside
    the user's home folder or a known project (403 `PATH_OUTSIDE`) and has `SKILL.md` (400 `SKILL_MISSING`).
    Links are skipped; `.git` and `node_modules` too.
  - multipart `file` (a .zip, at most 50 MB), `scope`, `project`: `SKILL.md` at the top or in the only top folder.
    Refused (400 `ZIP_UNSAFE`): absolute paths, `..`, drive letters, links and special files, repeated files;
    400 `ZIP_INVALID` for a damaged archive.
  The name is the front matter's `name` when it is a valid folder name, else the folder (or archive) name
  (400 `SKILL_NAME_INVALID`). At most 2000 files, 100 MB, 16 levels (400 `SKILL_TOO_LARGE` / `SKILL_TOO_DEEP`).
  409 `SKILL_EXISTS`. The skill is filled in a temporary folder and renamed into place.

## Code Mode (Claude)

Claude Code starts in Code Mode when `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE` is set. GodCLI passes it in the
`env` of the `--settings` file of each launch (its hook settings plus that variable): the user's
`settings.json` is never written, and sessions started outside GodCLI keep following it.

`CodeMode`:
```json
{ "enabled": true, "general": true, "generalSet": false, "session": null, "sessionId": "..." }
```
- `general` is the choice for new sessions; until it is set in GodCLI (`generalSet` false) it follows Claude's
  own configuration (`env` of the active account's `settings.json`, else GodCLI's environment).
- A session's **first launch in GodCLI fixes its mode** (`session`): the choice sent with the first message
  (`codeMode` of `POST /api/chat/send`), else the general one. Changing the general switch later does not change
  sessions already started; only their own switch does.
- `enabled` is what the session (or, without `sessionId`, a new session) starts with.

- `GET /api/codemode?sessionId=...` → `CodeMode`.
- `PUT /api/codemode` body `{ "enabled": true, "sessionId"?: "..." }` → `{ "codeMode": CodeMode, "waiting": false }`.
  400 `INVALID_CODE_MODE` without `enabled`, `INVALID` for a bad session id. With a session, its terminal is closed
  when idle so the next message resumes the session with the new mode; `waiting` true means it closes at the end of
  the running turn.

## Plugins (Claude)

Every Claude Code plugin installed in the active account, called `mods` in the routes. `interface` is true when its
`hooks/hooks.json` has a non-empty `modules` list, so it changes Claude's own interface. Plugins built into Claude Code
have no folder and are left out.

`Mod`: `{ "id": "theme@market", "name": "Nice theme", "marketplace": "market", "version": "1.0.0", "description": "...", "enabled": true, "scope": "user", "interface": true }`

- `GET /api/agents/claude/mods` → `{ "mods": Mod[] }`, from `claude plugin list --json` (active account) and the
  plugin's `.claude-plugin/plugin.json`. 404 `CLI_MISSING`, 502 `CLI_FAILED` / `MODS_UNREADABLE`.
- `PUT /api/agents/claude/mods/{id}` body `{ "enabled": true }` → `{ "mods": Mod[], "waiting": 0 }`: runs
  `claude plugin enable|disable <id> [--scope <scope>]` (arguments, never a shell; hidden window; 60 s timeout).
  Idle Claude terminals close so the next message starts with the mods; `waiting` counts those that close at the end
  of their turn. 400 `MOD_INVALID`, 404 `MOD_NOT_FOUND`.

## GodCLI's hooks (Claude, read only)

- `GET /api/agents/claude/hooks` →
```json
{ "file": "C:\\Users\\me\\.godcli\\claude-hooks-settings.json", "present": true, "valid": true,
  "command": "\"C:/.../godcli.exe\" hook", "program": "C:/.../godcli.exe", "programFound": true,
  "events": [{ "name": "PermissionRequest", "timeout": 86400, "async": false }] }
```

## CLI version

Version, latest release and the update button stay in `GET /api/agents` and `POST /api/agents/{provider}/update`.

## Interface

Settings → Agents: one card per agent (version, update) with sections Account, Permessi, MCP, Skill and, for
Claude, Code Mode, Plugin, Hook (the plugins are also in Settings → Plugins); Modelli lists the models. A project picker (the catalog's projects) appears for
Permessi, MCP and Skill. `CodeModeSwitch` (web/src/CodeModeSwitch.tsx) is the per-session switch for the composer
and the choice before a new session (`codeModeForNewSession()` in web/src/agentcfg.ts).
