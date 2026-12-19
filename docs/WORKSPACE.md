# Workspace: contract between server and interface

The files and git of a project, inside a session's tab: Chat | File | Git. The
project is the session's folder (`cwd`).

All routes need a signed-in user. Errors are `{"error": "...", "code": "..."}`.
Through the tunnel (phones) reading, editing, uploading and committing work;
deleting files, discarding changes, deleting a branch and pushing do not: those
routes answer 403 `LOCAL_ONLY` to a request that came through the tunnel
(`WorkspaceLocalOnly` in internal/server/workspace_routes.go lists them).

## Where paths may go

Every request names the project with `root`: an absolute folder that must be one
of the catalog's projects (`GET /api/projects`, compared without case on
Windows); otherwise 403 `ROOT_NOT_ALLOWED`. A UNC root (`\\\\server\\share`) is never
accepted.

`path` is relative to `root`, with `/` (a `\\` is read as `/`); `""` is the
project folder. Refused with 400 `PATH_INVALID`: `..`, a leading `/`, any `:`
(drives, NTFS streams), NUL, Windows device names (`NUL`, `con.txt`, `COM1`…),
and any path whose existing part, links and junctions followed, ends outside the
project. New names (create, rename, upload) are also refused with
400 `NAME_INVALID` when they hold `<>:"/\\|?*`, control characters, end with a
space or a dot, or are longer than 255 bytes.

## Files

`Entry`:
```json
{ "name": "main.go", "path": "src/main.go", "kind": "file", "link": false,
  "size": 120, "mtime": 1766140000000, "hidden": false, "ignored": false }
```
`kind` is `file` or `dir` (a link takes its target's kind and has `link: true`).
`hidden`: the name starts with a dot, or Windows marks it hidden. `ignored`:
.gitignore leaves it out (asked to git; false outside a repository). `mtime` in ms.

- `GET /api/workspace/tree?root=&path=` → `{ "path": "src", "entries": Entry[], "truncated": false }`.
  Folders first, then files, by name; `.git` is not listed; at most 5000 entries.
  400 `NOT_FOLDER`, 404 `PATH_NOT_FOUND`.
- `GET /api/workspace/file?root=&path=` → `File`:
```json
{ "path": "README.md", "name": "README.md", "size": 42, "mtime": 1766140000000,
  "hash": "<sha-256 of the bytes on disk>", "kind": "text",
  "content": "# Title\n", "eol": "crlf", "bom": false }
```
  `kind`: `text` (UTF-8 up to 2 MiB, `content` set, lines always ending in `\n`),
  `image` (png, jpg, gif, webp, bmp, ico, svg, avif: shown through `/raw`), `binary`
  (a NUL byte or not UTF-8) or `large` (over 2 MiB); the last three have no content.
  `eol` and `bom` say how the file is written on disk.
- `PUT /api/workspace/file` body `{ "root", "path", "content", "baseHash", "eol"?, "bom"?, "force"? }`
  → `File` without content, with the new `hash`. The file must exist. 409 `FILE_CHANGED`
  when the bytes on disk no longer have `baseHash` (changed by someone else since it
  was opened), unless `force: true`; through the tunnel `force` answers 403 `LOCAL_ONLY`
  (the version on disk would be lost). `content` lines are written with `\r\n` when
  `eol` is `crlf`, with a BOM when `bom`. The write goes to a temporary file renamed
  over the old one; through a link, the target is written. When the rename fails
  (another program holds the file open) the file is left as it was: 409 `FILE_LOCKED`,
  never a write in place. Content up to 4 MiB.
- `GET /api/workspace/raw?root=&path=` → the bytes (up to 50 MiB, else 413 `TOO_LARGE`).
  Pictures `inline` with their type; anything else `application/octet-stream` as an
  attachment. Always `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox`.
- `POST /api/workspace/create` body `{ "root", "path", "kind": "file" | "dir" }` → `Entry`.
  The parent must exist (404). 409 `PATH_EXISTS`, 400 `KIND_INVALID`.
- `POST /api/workspace/rename` body `{ "root", "from", "to" }` → `Entry` at the new place.
  Never over another file (409 `PATH_EXISTS`; a change of case only is allowed), never
  a folder into itself, never the project folder.
- `POST /api/workspace/delete` body `{ "root", "path", "permanent"?: false }` → `{ "trashed": true }`.
  Without `permanent` it goes to the Windows Recycle Bin, only on a fixed drive;
  elsewhere (other systems, network or removable drives) 409 `TRASH_UNAVAILABLE`, and
  the interface asks to confirm `permanent: true`, which deletes for good. The project
  folder is never deleted (400). Local only.
- `POST /api/workspace/upload?root=&path=<folder>&overwrite=1?` multipart, field `file`
  → `Entry`. One file per request (the interface sends one at a time and shows
  progress), at most 200 MiB (413). Only the last part of the file name is kept.
  409 `PATH_EXISTS` without `overwrite=1`; a folder or link is never replaced.
  Through the tunnel `overwrite=1` answers 403 `LOCAL_ONLY`.

Nothing is written, created, renamed, uploaded or deleted inside a `.git` folder:
403 `GIT_DIR`. Every segment of the path is checked in any case, with the trailing
dots and spaces Windows drops and the characters macOS ignores, and as the 8.3 short
name (`GIT~1`); then where the path really is (links, junctions and short names
resolved by the handle's final path) is checked again. Hooks, `config` and the
other files there are programs or settings git runs: a write through GodCLI must
never become a program GodCLI's own git starts.

## Search

- `GET /api/workspace/files?root=` → `{ "files": ["src/main.go", ...], "truncated": false }`:
  every file for the search by name (the interface ranks them with fuzzy.ts). In a
  repository what git lists (tracked and new, without what .gitignore excludes, without
  deleted ones); elsewhere a walk that skips `.git`, `node_modules`, `.venv`,
  `__pycache__`, `.hg`, `.svn`. At most 20,000 files.
- `GET /api/workspace/search?root=&q=&case=1?&regex=1?` →
```json
{ "results": [ { "path": "src/main.go", "line": 3, "col": 23, "text": "func main() { println(\"needle\") }" } ],
  "truncated": false, "engine": "rg" }
```
  Case ignored unless `case=1`; `q` is plain text unless `regex=1` (RE2 syntax,
  checked first: 400 `QUERY_INVALID` when invalid, empty or over 500 bytes). With rg
  installed it runs rg (which follows .gitignore), else Go reads the file list above.
  Files over 2 MiB and binary files are skipped; at most 50 lines per file, 500
  results and 10 seconds (`truncated` then). `col` counts characters from 1; `text`
  is the line, cut to 400 characters around the match.

## Git

Git runs as `git` from PATH, arguments in an array, with `GIT_TERMINAL_PROMPT=0`,
`GCM_INTERACTIVE=never`, no editor or pager, literal pathspecs, a hidden window and a
timeout (30 s; 2 min for commit, fetch, pull and push). A repository's own config may
not make it run a program: every run gets `-c core.fsmonitor=false`,
`-c core.hooksPath=<an empty folder of GodCLI>` and `-c protocol.ext.allow=never`.
`core.sshCommand` is empty for the commands that never connect; for fetch, pull and
push it is the one in the user's global or system git config (else `GIT_SSH`, else
`ssh`), passed on the command line, so the one in `.git/config` is never used.
`GIT_SSH_COMMAND`, when set, still wins as git always does. Git's own message comes back
in `error` with 409 `GIT_FAILED` (addresses with `user:token@` and known token shapes
removed). 409 `NOT_A_REPO` outside a repository, 409 `GIT_MISSING` without git.
Changes are those inside the project folder (a project can be a subfolder of a
repository); paths are relative to the project.

`GitStatus`:
```json
{ "repo": true, "branch": "main", "detached": false, "head": "a1b2c3d", "hasHead": true,
  "upstream": "origin/main", "ahead": 1, "behind": 0, "remotes": ["origin"],
  "files": [ { "path": "src/a.go", "orig": "", "index": "M", "worktree": ".", "kind": "modified",
               "staged": true, "unstaged": false } ],
  "truncated": false }
```
`kind`: `modified`, `added`, `deleted`, `renamed` (with `orig`), `untracked` or
`conflicted`; `index` and `worktree` are git's X and Y letters. Outside a repository
`{ "repo": false }` (and `gitMissing: true` without git). At most 5000 files.

- `GET /api/workspace/git/status?root=` → `GitStatus`.
- `GET /api/workspace/git/diff?root=&path=&staged=1?&untracked=1?` → `{ "diff": "<unified diff>", "truncated": false }`.
  `staged`: index against HEAD; otherwise working tree against the index; `untracked`:
  the new file against nothing. At most 1 MiB.
- `POST /api/workspace/git/stage` body `{ "root", "paths": [...], "all"?: bool }` → `GitStatus`
  (`git add -A`, deletions included; `all`: the whole project folder).
- `POST /api/workspace/git/unstage` same body → `GitStatus` (`git restore --staged`;
  before the first commit `git rm --cached`).
- `POST /api/workspace/git/discard` body `{ "root", "paths" }` → `GitStatus`. Tracked files
  go back to HEAD (staged and not); new files are removed, to the Recycle Bin when there
  is one; a staged rename is undone. Local only; the interface asks first.
- `POST /api/workspace/git/commit` body `{ "root", "message" }` → `{ "commit": "a1b2c3d", "status": GitStatus }`.
  Commits what is staged; never amend. Hooks do not run (pre-commit, commit-msg,
  post-commit…), for commits as for every other git command GodCLI runs: a hook is a
  program, and one GodCLI could have written (in a tracked hooks folder such as
  `.husky`, which `core.hooksPath` may name) must not run by GodCLI's own hand. Commit
  from a terminal for the hooks to run. 400 `MESSAGE_INVALID` when empty or
  over 20,000 characters.
- `GET /api/workspace/git/log?root=&skip=0&limit=50` → `{ "commits": Commit[], "more": true }`,
  newest first, `limit` at most 200. `Commit`:
  `{ "hash", "short", "author", "email", "time": <ms>, "parents": [...], "subject" }`.
- `GET /api/workspace/git/commit?root=&hash=` → `Commit` plus `body`, `diff` (up to 2 MiB)
  and `truncated`. `hash`: 4 to 64 hex digits, else 400 `REF_INVALID`.
- `GET /api/workspace/git/branches?root=` → `{ "branches": Branch[] }`, local then remote:
  `{ "name", "remote", "current", "head", "upstream", "track": "ahead 1, behind 2", "time", "subject", "merged" }`.
  `merged`: a local branch already merged into the current one.
- `POST /api/workspace/git/branches` body `{ "root", "name", "from"? }` → `GitStatus`: creates the
  branch and switches to it. Names git refuses, or starting with `-`: 400 `REF_INVALID`.
- `POST /api/workspace/git/checkout` body `{ "root", "name", "remote"?: bool }` → `GitStatus`.
  A remote branch (`origin/x`) gets a local `x` that tracks it (or switches to `x` if it exists).
- `POST /api/workspace/git/branches/delete` body `{ "root", "name" }` → `GitStatus`. Only a
  merged branch (`git branch -d`; git refuses the others and the current one). Local only.
- `POST /api/workspace/git/fetch` | `pull` | `push` body `{ "root" }` → `GitStatus`. Fetch
  prunes; pull is `--ff-only` (never a merge or a rebase); push is never forced, and a
  branch without upstream is pushed to `origin` (or the only remote) with
  `--set-upstream` (409 `NO_REMOTE` otherwise). Push is local only.

## Interface

- The session header switches Chat | Terminale | File | Git (on a phone, a menu).
  Alt+1, Alt+2, Alt+3 switch Chat, File, Git; Ctrl+P opens a file by name; Ctrl+Shift+F
  searches the contents. File and Git load on first use and stay while the tab is open.
- Files: lazy tree with filter (fuzzy on every file), hidden and ignored entries dimmed,
  menu on right click (new file or folder, upload, rename, delete, copy path, show in
  Explorer when `GET /api/desktop` says `available`), drag and drop to upload.
- Editor: CodeMirror 6, loaded on first use, highlighting by extension, Ctrl+S, a dot for
  unsaved changes, a question before leaving them, `FILE_CHANGED` and a changed file on
  window focus shown as a conflict (reload or overwrite). Markdown preview (markdown.ts),
  pictures through `/raw`, binary and large files not opened.
- Inline code and relative links in the chat that name a file of the folder
  (`src/app.ts:12`, `C:\\proj\\a.go:3:4`, `x.tsx#L9`) open it in File at that line.
