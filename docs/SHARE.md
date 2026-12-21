# Sessions kept in the project: contract between server and interface

A project can keep its conversations inside its own folder, in `.godcli/sessions`, so that
another GodCLI with the same folder (Dropbox, OneDrive, Google Drive… synced on two computers)
sees them and can go on with them. Code: `internal/projshare`, `internal/server/share_routes.go`,
`web/src/share.ts`, `web/src/CloudSettings.tsx` (the "Cloud" section of the settings).

GodCLI's database is never shared: two programs writing one SQLite file through a sync client
lose data. Only plain files go to the project folder, one conversation each.

## Files in the project

- `.godcli/sessions/.gitignore` = `*` (conversations never go into git by mistake).
- `.godcli/sessions/<provider>/<id>.jsonl`: the transcript (Claude or Codex), complete lines only.
- `.godcli/sessions/<provider>/<id>.json`: the manifest:
  `{ version, provider, id, root, rel?, sha256, size, meta: {title?, pinned?, archived?, parent?}, metaSha, machine, updatedAt }`.
  `root` is the project folder on the computer that wrote it; paths inside the transcript name it,
  and are changed to this computer's folder when the copy comes here (only where the whole
  folder name matches). `rel` is, for Codex, the rollout's dated path under its sessions folder.

## Which projects share

A project shares when the user turned it on here (`share_projects.mode = 'on'`); when not set,
when its folder already holds `.godcli/sessions` (another computer shares it) or it lies in the
cloud folder chosen in the settings (`share_config.cloudRoot`), or "share every project" is on
(`share_config.shareAll = '1'`). `'off'` wins over all of them.

## A round (every 30 s, and at once when turned on)

Per session, three things are compared: the local transcript (size and mtime), the shared copy
(its sha256) and what this computer last synced (`share_sessions`).

- Only here: copied to the project. Only in the project and never seen here: written where the
  CLI finds it (Claude: beside the project's other sessions, else `<active account>/projects/<folder
  with every non-alphanumeric character as ->/`; Codex: `<active account>/sessions/<rel>`).
  Seen before but gone here (deleted): left alone both ways.
- One side changed: that side is copied. A session open in a terminal here is not replaced (next round).
- Both changed: if one contains the other, the longer wins; otherwise the shared version becomes a
  new session here (forked, new id, titled "<title> (<computer>)") and this one goes to the project.
- A shared copy whose size or sha256 does not match its manifest is still syncing: skipped.
- Name, favourite, trash and parent follow the side that changed since the last round (this
  computer when both did). A parent not here yet is applied in a later round.

## Memory and global instructions

Each round also syncs Claude's memory of the project (`<claude projects>/<project folder>/memory/*.md`,
beside the project's Claude sessions) with `.godcli/memory/claude/` in the project, file by file:
the side that changed since the last round wins (table `share_files`), a file deleted on one side
is deleted on the other, and when both changed the shared version is kept as `<name> (cloud).md`.

With "share global instructions" on (`share_config.shareGlobal = '1'`, needs the cloud folder),
`CLAUDE.md` of Claude's own folder and `AGENTS.md` of Codex's follow
`<cloud folder>/.godcli/global/<agent>/` the same way. `PUT /api/share` takes `shareGlobal`;
400 `SHARE_GLOBAL` without a cloud folder.

Not shared: Claude subagent transcripts, Cursor/OpenCode/Ollama/API sessions, sessions started in
a subfolder of the project.

## Routes (signed-in user)

- `GET /api/share` → `{ cloudRoot, clouds: [{name, path, kind}], projects: Status[] }`.
- `GET /api/share` also gives `shareAll`.
- `PUT /api/share` `{ cloudRoot?, shareAll? }` (`cloudRoot: ""` for none) → the same. 400 `INVALID_PATH`.
- `GET /api/projects/share?path=` → `Status`: `{ path, enabled, found, count, last?: {at, exported, imported, conflicts, waiting, errors?} }`.
- `PUT /api/projects/share` `{ path, enabled }` → `Status` (turning on syncs at once).
- `POST /api/projects/share/sync` `{ path }` → `Status`. 400 `NOT_SHARED`.

## Chat attachments

An attachment uploaded in the chat of a shared project's session asks the person whether it goes
to the cloud too. Yes: `POST /api/projects/share/asset {project, name}` copies
`<assets>/<name>` into `<project>/.godcli/assets/` (with a `.gitignore`). Manifests carry the
writer's assets folder (`assets`); importing a session copies the shared attachments missing
locally into this computer's assets folder and rewrites that folder's path in the transcript.
